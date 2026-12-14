package tunnel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
)

// RFC 4254 wire payloads for direct-tcpip, tcpip-forward, and forwarded-tcpip.
type directTCPIPPayload struct {
	DestAddr   string
	DestPort   uint32
	OriginAddr string
	OriginPort uint32
}

type tcpipForwardRequest struct {
	BindAddr string
	BindPort uint32
}

type tcpipForwardResponse struct {
	BoundPort uint32
}

type forwardedTCPIPPayload struct {
	ConnectedAddr string
	ConnectedPort uint32
	OriginAddr    string
	OriginPort    uint32
}

func startEchoServer(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return h, p
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick free port: %v", err)
	}
	defer ln.Close()
	_, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return p
}

func startForwardingSSHServer(t *testing.T) (domain.Machine, *domain.Identity) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == "tun-pw" {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ssh listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(c, sc)
				if err != nil {
					return
				}
				defer sConn.Close()

				// Track remote (-R) listeners for this connection.
				var rmu sync.Mutex
				remoteListeners := make(map[string]net.Listener)
				defer func() {
					rmu.Lock()
					for _, rl := range remoteListeners {
						_ = rl.Close()
					}
					rmu.Unlock()
				}()

				// Handle global requests (tcpip-forward / cancel-tcpip-forward).
				go func() {
					for req := range reqs {
						switch req.Type {
						case "tcpip-forward":
							var payload tcpipForwardRequest
							if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
								_ = req.Reply(false, nil)
								continue
							}
							bindAddr := net.JoinHostPort(payload.BindAddr, strconv.Itoa(int(payload.BindPort)))
							rl, err := net.Listen("tcp", bindAddr)
							if err != nil {
								_ = req.Reply(false, nil)
								continue
							}
							_, actualPortStr, _ := net.SplitHostPort(rl.Addr().String())
							actualPort, _ := strconv.Atoi(actualPortStr)
							key := fmt.Sprintf("%s:%d", payload.BindAddr, payload.BindPort)
							rmu.Lock()
							remoteListeners[key] = rl
							rmu.Unlock()

							_ = req.Reply(true, ssh.Marshal(&tcpipForwardResponse{BoundPort: uint32(actualPort)}))

							go func(listener net.Listener, bindHost string, boundPort uint32) {
								for {
									rc, err := listener.Accept()
									if err != nil {
										return
									}
									go func(in net.Conn) {
										defer in.Close()
										oHost, oPortStr, _ := net.SplitHostPort(in.RemoteAddr().String())
										oPort, _ := strconv.Atoi(oPortStr)
										ch, chReqs, err := sConn.OpenChannel("forwarded-tcpip", ssh.Marshal(&forwardedTCPIPPayload{
											ConnectedAddr: bindHost,
											ConnectedPort: boundPort,
											OriginAddr:    oHost,
											OriginPort:    uint32(oPort),
										}))
										if err != nil {
											return
										}
										defer ch.Close()
										go ssh.DiscardRequests(chReqs)
										var copyWG sync.WaitGroup
										copyWG.Add(2)
										go func() {
											defer copyWG.Done()
											_, _ = io.Copy(ch, in)
											_ = ch.CloseWrite()
										}()
										go func() {
											defer copyWG.Done()
											_, _ = io.Copy(in, ch)
											if cw, ok := in.(interface{ CloseWrite() error }); ok {
												_ = cw.CloseWrite()
											}
										}()
										copyWG.Wait()
									}(rc)
								}
							}(rl, payload.BindAddr, uint32(actualPort))
						case "cancel-tcpip-forward":
							var payload tcpipForwardRequest
							if err := ssh.Unmarshal(req.Payload, &payload); err == nil {
								key := fmt.Sprintf("%s:%d", payload.BindAddr, payload.BindPort)
								rmu.Lock()
								if rl, ok := remoteListeners[key]; ok {
									_ = rl.Close()
									delete(remoteListeners, key)
								}
								rmu.Unlock()
							}
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						default:
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}
				}()

				// Handle direct-tcpip channels (-L).
				for newCh := range chans {
					if newCh.ChannelType() != "direct-tcpip" {
						_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					var payload directTCPIPPayload
					if err := ssh.Unmarshal(newCh.ExtraData(), &payload); err != nil {
						_ = newCh.Reject(ssh.ConnectionFailed, "bad payload")
						continue
					}
					target := net.JoinHostPort(payload.DestAddr, strconv.Itoa(int(payload.DestPort)))
					dst, err := net.DialTimeout("tcp", target, 5*time.Second)
					if err != nil {
						_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
						continue
					}
					ch, chReqs, err := newCh.Accept()
					if err != nil {
						_ = dst.Close()
						continue
					}
					go ssh.DiscardRequests(chReqs)
					go func() {
						defer ch.Close()
						defer dst.Close()
						var copyWG sync.WaitGroup
						copyWG.Add(2)
						go func() {
							defer copyWG.Done()
							_, _ = io.Copy(dst, ch)
							if cw, ok := dst.(interface{ CloseWrite() error }); ok {
								_ = cw.CloseWrite()
							}
						}()
						go func() {
							defer copyWG.Done()
							_, _ = io.Copy(ch, dst)
							_ = ch.CloseWrite()
						}()
						copyWG.Wait()
					}()
				}
			}(conn)
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})

	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "bastion",
		RemoteAddress: h,
		RemotePort:    pStr,
		Attachment:    map[string]string{},
	}
	m.SetUsername("tunuser")
	return m, &domain.Identity{ID: uuid.New(), Password: "tun-pw"}
}

func TestLocalAndRemotePortForwardsAndContextShutdown(t *testing.T) {
	echoHost, echoPort := startEchoServer(t)
	machine, identity := startForwardingSSHServer(t)

	dialer := func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
		if machineID != machine.ID {
			return nil, fmt.Errorf("unknown machine %s", machineID)
		}
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		return tssh.Dial(ctx, tssh.DialOptions{
			Machine:        machine,
			Identity:       identity,
			HostKeyChecker: checker,
		})
	}

	mgr, err := NewManager(dialer)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.StopAll()

	// 1. Local (-L) forward test.
	localPort := freeLoopbackPort(t)
	pfLocal := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           localPort,
		TargetHost:         echoHost,
		TargetPort:         echoPort,
		UsingMachine:       &machine.ID,
	}
	if err := mgr.Start(context.Background(), pfLocal); err != nil {
		t.Fatalf("Start local forward: %v", err)
	}

	// Duplicate Start must fail with ErrAlreadyRunning.
	if err := mgr.Start(context.Background(), pfLocal); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("duplicate Start = %v, want ErrAlreadyRunning", err)
	}

	st, ok := mgr.Status(pfLocal.ID)
	if !ok || st.State != StateActive {
		t.Fatalf("local status = (%+v, %v), want StateActive", st, ok)
	}

	// Send payload through local forward and verify echo round-trip.
	conn, err := net.DialTimeout("tcp", st.ListenAddr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial local tunnel %s: %v", st.ListenAddr, err)
	}
	msg := "hello-local-tunnel"
	if _, err := conn.Write([]byte(msg)); err != nil {
		t.Fatalf("write: %v", err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	reply, err := io.ReadAll(conn)
	_ = conn.Close()
	if err != nil || string(reply) != msg {
		t.Fatalf("local tunnel echo = (%q, %v), want (%q, nil)", string(reply), err, msg)
	}

	// Wait briefly for counters to settle.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, _ = mgr.Status(pfLocal.ID)
		if st.TotalConns == 1 && st.ActiveConns == 0 && st.BytesIn == int64(len(msg)) && st.BytesOut == int64(len(msg)) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.TotalConns != 1 || st.ActiveConns != 0 || st.BytesIn != int64(len(msg)) || st.BytesOut != int64(len(msg)) {
		t.Fatalf("unexpected local tunnel counters: %+v", st)
	}

	if err := mgr.Stop(pfLocal.ID); err != nil {
		t.Fatalf("Stop local forward: %v", err)
	}
	st, ok = mgr.Status(pfLocal.ID)
	if !ok || st.State != StateStopped {
		t.Fatalf("status after Stop = (%+v, %v), want StateStopped", st, ok)
	}
	if err := mgr.Stop(pfLocal.ID); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("second Stop = %v, want ErrNotRunning", err)
	}

	// 2. Remote (-R) forward test + parent context cancel shutdown.
	remotePort := freeLoopbackPort(t)
	pfRemote := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardRemote,
		BindPort:           remotePort,
		TargetHost:         echoHost,
		TargetPort:         echoPort,
		UsingMachine:       &machine.ID,
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := mgr.Start(ctx, pfRemote); err != nil {
		t.Fatalf("Start remote forward: %v", err)
	}
	rst, ok := mgr.Status(pfRemote.ID)
	if !ok || rst.State != StateActive {
		t.Fatalf("remote status = (%+v, %v), want StateActive", rst, ok)
	}

	rConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", remotePort), 2*time.Second)
	if err != nil {
		t.Fatalf("dial remote tunnel port %d: %v", remotePort, err)
	}
	rMsg := "hello-remote-tunnel"
	if _, err := rConn.Write([]byte(rMsg)); err != nil {
		t.Fatalf("write remote: %v", err)
	}
	if tc, ok := rConn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	rReply, err := io.ReadAll(rConn)
	_ = rConn.Close()
	if err != nil || string(rReply) != rMsg {
		t.Fatalf("remote tunnel echo = (%q, %v), want (%q, nil)", string(rReply), err, rMsg)
	}

	// Cancel parent context -> tunnel must shut down cleanly to StateStopped.
	cancel()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rst, _ = mgr.Status(pfRemote.ID)
		if rst.State == StateStopped {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rst.State != StateStopped {
		t.Fatalf("expected remote tunnel StateStopped after ctx cancel, got %+v", rst)
	}
	if len(mgr.ListStatuses()) != 2 {
		t.Fatalf("ListStatuses len = %d, want 2", len(mgr.ListStatuses()))
	}
}
