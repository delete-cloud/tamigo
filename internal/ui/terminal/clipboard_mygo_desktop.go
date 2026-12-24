//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"reflect"
	"sync"

	pluginterm "github.com/egoist/mygo/plugins/terminal"
)

// MyGo beta.14 starts reading Conn inside New. Don't lose an OSC 52 in
// the first packet before the write observer is attached. Local PTYs
// start when the plugin view is shown.
type desktopStartupConn struct {
	PTYConn
	ready <-chan struct{}
}

func (c desktopStartupConn) Read(b []byte) (int, error) {
	<-c.ready
	return c.PTYConn.Read(b)
}

// observeBlockedWrites is the only dependency on MyGo beta.14 internals.
// OnClipboardRequest only handles reads. OnCopy runs AFTER SetText and never
// sees denied writes. Both local and SSH writes go through vt.Effects.Clipboard
// under Terminal.mu. Keep Ghostty's parser and the plugin's own decision,
// observing only refused non-PRIMARY writes. Replace with a public write
// request hook once available.
//
// Resolve by name and exact type, never by hardcoded offsets. On an incompatible
// layout leave the plugin's original policy intact.
func observeBlockedWrites(t *pluginterm.Terminal, blocked func(string)) func(bool) {
	root := reflect.ValueOf(t).Elem()
	mu := mygoField[sync.Mutex](root, "mu")
	opts := mygoField[pluginterm.Options](root, "opts")
	if mu == nil || opts == nil {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	vt := root.FieldByName("term")
	if vt.Kind() != reflect.Pointer || vt.IsNil() || vt.Elem().Kind() != reflect.Struct {
		return nil
	}
	write := mygoField[func(string, bool) bool](vt.Elem().FieldByName("effects"), "Clipboard")
	if write == nil || *write == nil {
		return nil
	}
	original := *write
	*write = func(text string, primary bool) bool {
		ok := original(text, primary)
		if !ok && !primary && opts.NoClipboardWrite {
			blocked(text)
		}
		return ok
	}
	return func(allow bool) {
		mu.Lock()
		opts.NoClipboardWrite = !allow
		mu.Unlock()
	}
}

func mygoField[T any](parent reflect.Value, name string) *T {
	if parent.Kind() != reflect.Struct {
		return nil
	}
	f := parent.FieldByName(name)
	if !f.CanAddr() || f.Type() != reflect.TypeFor[T]() {
		return nil
	}
	return (*T)(f.Addr().UnsafePointer())
}
