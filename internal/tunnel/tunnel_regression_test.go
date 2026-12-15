package tunnel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
)

// startStallingDirectTCPIPServer accepts SSH connections and intentionally stalls
// every direct-tcpip channel open request until the SSH connection closes.
func startStallingDirectTCPIPServer(t *testing.T) (domain.Machine, *domain.Identity, chan struct{}) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	dialArrived := make(chan struct{}, 1)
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
				sConn, chans, reqs, err := ssh.NewServerConn(conn, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() == "direct-tcpip" {
						select {
						case dialArrived <- struct{}{}:
						default:
						}
						// Intentionally do NOT accept or reject: wait until SSH conn closes.
						_ = sConn.Wait()
						return
					}
					_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
				}
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "stalling-bastion",
		RemoteAddress: h,
		RemotePort:    pStr,
		Attachment:    map[string]string{},
	}
	m.SetUsername("u")
	m.SetSignsInWithoutCredentials(true)
	return m, nil, dialArrived
}

func TestStopDoesNotDeadlockOnHungForwardLocalDial(t *testing.T) {
	machine, _, dialArrived := startStallingDirectTCPIPServer(t)
	dialer := func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		return tssh.Dial(ctx, tssh.DialOptions{
			Machine:        machine,
			HostKeyChecker: checker,
		})
	}
	mgr, err := NewManager(dialer)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.StopAll()

	localPort := freeLoopbackPort(t)
	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           localPort,
		TargetHost:         "10.255.255.1",
		TargetPort:         9999,
		UsingMachine:       &machine.ID,
	}
	if err := mgr.Start(context.Background(), pf); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Trigger a local connection that stalls inside sshClient.Dial("tcp", targetAddr).
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", localPort), 2*time.Second)
	if err != nil {
		t.Fatalf("dial local listener: %v", err)
	}
	defer c.Close()

	select {
	case <-dialArrived:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for direct-tcpip request to reach server")
	}

	stopDone := make(chan error, 1)
	go func() {
		stopDone <- mgr.Stop(pf.ID)
	}()

	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Stop failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop() deadlocked waiting on hung ForwardLocal dial")
	}
}

func TestStartAndConcurrentStatusHasNoDataRaceAndValidatesBindHost(t *testing.T) {
	machine, identity := startForwardingSSHServer(t)
	dialer := func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
		time.Sleep(15 * time.Millisecond)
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

	// Invalid bind.host must be rejected fail-fast.
	badPF := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           freeLoopbackPort(t),
		TargetHost:         "127.0.0.1",
		TargetPort:         8080,
		UsingMachine:       &machine.ID,
		Attachment:         map[string]string{AttachmentKeyBindHost: "not a valid host!!"},
	}
	if err := mgr.Start(context.Background(), badPF); err == nil {
		_ = mgr.Stop(badPF.ID)
		t.Fatal("expected Start to reject invalid bind.host")
	}

	// Concurrent Status() polling while Start() transitions Starting -> Active must not race.
	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           freeLoopbackPort(t),
		TargetHost:         "127.0.0.1",
		TargetPort:         8080,
		UsingMachine:       &machine.ID,
	}
	stopPoll := make(chan struct{})
	var pollWG sync.WaitGroup
	pollWG.Add(1)
	go func() {
		defer pollWG.Done()
		for {
			select {
			case <-stopPoll:
				return
			default:
				_, _ = mgr.Status(pf.ID)
				_ = mgr.ListStatuses()
			}
		}
	}()
	err = mgr.Start(context.Background(), pf)
	close(stopPoll)
	pollWG.Wait()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	_ = strconv.Itoa(pf.BindPort)
}

// startStallingRemoteForwardServer accepts SSH connections and stalls either on
// "tcpip-forward" (during StateStarting) or on "cancel-tcpip-forward" (during Stop()).
func startStallingRemoteForwardServer(t *testing.T, stallOn string) (domain.Machine, chan struct{}) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	arrived := make(chan struct{}, 2)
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
				sConn, chans, reqs, err := ssh.NewServerConn(conn, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go func() {
					for newCh := range chans {
						_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
					}
				}()
				for req := range reqs {
					switch req.Type {
					case "tcpip-forward":
						if stallOn == "tcpip-forward" {
							select {
							case arrived <- struct{}{}:
							default:
							}
							_ = sConn.Wait()
							return
						}
						var payload tcpipForwardRequest
						_ = ssh.Unmarshal(req.Payload, &payload)
						_ = req.Reply(true, ssh.Marshal(&tcpipForwardResponse{BoundPort: payload.BindPort}))
					case "cancel-tcpip-forward":
						if stallOn == "cancel-tcpip-forward" {
							select {
							case arrived <- struct{}{}:
							default:
							}
							_ = sConn.Wait()
							return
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
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "stalling-remote-fwd",
		RemoteAddress: h,
		RemotePort:    pStr,
		Attachment:    map[string]string{},
	}
	m.SetUsername("u")
	m.SetSignsInWithoutCredentials(true)
	return m, arrived
}

func TestH8RemoteForwardStopDuringStartingAndHungCancel(t *testing.T) {
	t.Run("stop_during_StateStarting_hung_remote_listen", func(t *testing.T) {
		machine, arrived := startStallingRemoteForwardServer(t, "tcpip-forward")
		dialer := func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
			checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
			return tssh.Dial(ctx, tssh.DialOptions{
				Machine:        machine,
				HostKeyChecker: checker,
			})
		}
		mgr, err := NewManager(dialer)
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.StopAll()

		pf := domain.PortForward{
			ID:                 uuid.New(),
			ForwardOrientation: domain.ForwardRemote,
			BindPort:           freeLoopbackPort(t),
			TargetHost:         "127.0.0.1",
			TargetPort:         8080,
			UsingMachine:       &machine.ID,
		}

		startDone := make(chan error, 1)
		go func() {
			startDone <- mgr.Start(context.Background(), pf)
		}()

		select {
		case <-arrived:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for tcpip-forward request")
		}

		stopDone := make(chan error, 1)
		go func() {
			stopDone <- mgr.Stop(pf.ID)
		}()

		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop during StateStarting failed: %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Stop() deadlocked while remote forward was in StateStarting (hung sshClient.Listen)")
		}

		select {
		case err := <-startDone:
			if err == nil {
				t.Fatal("expected Start to return error after Stop during StateStarting")
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Start() did not return after Stop during StateStarting")
		}
	})

	t.Run("stop_during_StateActive_hung_cancel_tcpip_forward", func(t *testing.T) {
		machine, _ := startStallingRemoteForwardServer(t, "cancel-tcpip-forward")
		dialer := func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
			checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
			return tssh.Dial(ctx, tssh.DialOptions{
				Machine:        machine,
				HostKeyChecker: checker,
			})
		}
		mgr, err := NewManager(dialer)
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.StopAll()

		pf := domain.PortForward{
			ID:                 uuid.New(),
			ForwardOrientation: domain.ForwardRemote,
			BindPort:           freeLoopbackPort(t),
			TargetHost:         "127.0.0.1",
			TargetPort:         8080,
			UsingMachine:       &machine.ID,
		}
		if err := mgr.Start(context.Background(), pf); err != nil {
			t.Fatalf("Start: %v", err)
		}

		stopDone := make(chan error, 1)
		go func() {
			stopDone <- mgr.Stop(pf.ID)
		}()

		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop on hung cancel-tcpip-forward failed: %v", err)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("Stop() deadlocked calling listener.Close() before closing sshClient transport")
		}
	})
}

func TestH8StartupFailureRecordsStateErrorNotStateStopped(t *testing.T) {
	t.Run("dial_failure_records_StateError_with_diagnostic", func(t *testing.T) {
		dialErr := errors.New("ssh handshake refused by remote")
		mgr, err := NewManager(func(ctx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
			return nil, dialErr
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.StopAll()

		var (
			mu       sync.Mutex
			statuses []TunnelStatus
		)
		mgr.SetOnStatusChange(func(st TunnelStatus) {
			mu.Lock()
			statuses = append(statuses, st)
			mu.Unlock()
		})

		mid := uuid.New()
		pf := domain.PortForward{
			ID:                 uuid.New(),
			ForwardOrientation: domain.ForwardLocal,
			BindPort:           freeLoopbackPort(t),
			TargetHost:         "127.0.0.1",
			TargetPort:         8080,
			UsingMachine:       &mid,
		}
		if err := mgr.Start(context.Background(), pf); !errors.Is(err, dialErr) {
			t.Fatalf("Start err = %v, want wrapping %v", err, dialErr)
		}

		st, ok := mgr.Status(pf.ID)
		if !ok {
			t.Fatal("expected Status(pf.ID) to exist after startup failure")
		}
		if st.State != StateError {
			t.Fatalf("Status.State = %q, want %q", st.State, StateError)
		}
		if !strings.Contains(st.Error, dialErr.Error()) {
			t.Fatalf("Status.Error = %q, want containing %q", st.Error, dialErr.Error())
		}

		mu.Lock()
		lastNotified := statuses[len(statuses)-1]
		mu.Unlock()
		if lastNotified.State != StateError || !strings.Contains(lastNotified.Error, dialErr.Error()) {
			t.Fatalf("last onChange status = %+v, want StateError with %q", lastNotified, dialErr.Error())
		}
	})

	t.Run("cancelled_start_records_StateStopped", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		mgr, err := NewManager(func(dCtx context.Context, machineID uuid.UUID) (*tssh.Client, error) {
			cancel()
			return nil, dCtx.Err()
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.StopAll()

		mid := uuid.New()
		pf := domain.PortForward{
			ID:                 uuid.New(),
			ForwardOrientation: domain.ForwardLocal,
			BindPort:           freeLoopbackPort(t),
			TargetHost:         "127.0.0.1",
			TargetPort:         8080,
			UsingMachine:       &mid,
		}
		if err := mgr.Start(ctx, pf); err == nil {
			t.Fatal("expected error from cancelled Start")
		}
		st, ok := mgr.Status(pf.ID)
		if !ok {
			t.Fatal("expected Status(pf.ID) after cancelled Start")
		}
		if st.State != StateStopped || st.Error != "" {
			t.Fatalf("cancelled Start status = %+v, want StateStopped with empty Error", st)
		}
	})
}
