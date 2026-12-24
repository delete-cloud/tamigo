package ssh

import (
	"context"
	"errors"
	"io"

	"golang.org/x/crypto/ssh"
)

// RunSnippetStream consumes a dedicated client. Closing the transport also
// interrupts a blocked NewSession or exec request. It cannot guarantee that a
// remote child process exits. The two writers may receive data concurrently.
func (c *Client) RunSnippetStream(ctx context.Context, cmd string, stdout, stderr io.Writer) (int, error) {
	if c == nil || c.raw == nil {
		return -1, ErrSessionClosed
	}
	defer c.Close()
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()

	session, err := c.raw.NewSession()
	if err == nil && ctx.Err() == nil {
		session.Stdout, session.Stderr = stdout, stderr
		err = session.Run(cmd)
	}
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if err == nil {
		return 0, nil
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus(), nil
	}
	return -1, err
}
