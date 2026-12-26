package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

const reconnectAttempts = 3

var errTargetChanged = errors.New("server changed, reopen the terminal")

func (c *Controller) matchesTarget(tab *Tab) bool {
	return tab.IsLocal || c.app == nil || (tab.machine.ID == tab.MachineID && c.app.MatchesMachine(tab.machine))
}

// Retry only transport failures. A server-reported exit (even non-zero),
// authentication failure and host key rejection all require user action.
func transientSSHError(err error) bool {
	var exit *xssh.ExitError
	var key *tssh.HostKeyError
	if errors.Is(err, context.Canceled) || errors.As(err, &exit) || errors.As(err, &key) {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) {
		// A missing local agent socket isn't a network outage.
		return !strings.HasPrefix(op.Net, "unix")
	}
	var lost *xssh.ExitMissingError
	var netErr net.Error
	return errors.As(err, &lost) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) ||
		(errors.As(err, &netErr) && netErr.Timeout())
}

// Called on the UI thread. The dial context owns both the PTY and its timer.
func (c *Controller) retryMessage(ctx context.Context, tab *Tab, seq uint64, attempt int, err error) string {
	if tab.IsLocal || tab.MachineID == uuid.Nil || !transientSSHError(err) {
		return err.Error()
	}
	if tab.machine.ProxyCommand() != "" || !c.matchesTarget(tab) {
		return err.Error()
	}
	if attempt >= reconnectAttempts {
		return fmt.Sprintf(trPeek(c.app, i18n.KeyTerminalReconnectAttemptsFailed), err, attempt)
	}
	delay := c.retryDelay
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			c.connect(tab, seq, attempt+1)
		}
	}()
	return fmt.Sprintf(trPeek(c.app, i18n.KeyTerminalReconnectInFmt), err, delay, attempt+1, reconnectAttempts)
}
