//go:build ios || android

package opendalnative

import (
	"errors"
	"sync"

	"github.com/delete-cloud/tamio-mygo/internal/opendalnative/mobilebridge"
	"github.com/egoist/mygo/native"
)

type mobileBackend struct {
	engine mobilebridge.Engine
}

var (
	mobileOnce sync.Once
	mobileBe   *mobileBackend
	mobileErr  error
)

func loadBackend() (nativeBackend, error) {
	mobileOnce.Do(func() {
		eng, err := mobilebridge.NewEngine()
		if err != nil {
			mobileErr = err
			return
		}
		mobileBe = &mobileBackend{engine: eng}
	})
	if mobileErr != nil {
		return nil, mobileErr
	}
	return mobileBe, nil
}

func mapMobileErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var ne *native.Error
	if errors.As(err, &ne) && ne.Domain == "TamioOpenDAL" {
		return mapStatusError(op, int32(ne.Number), ne.Message)
	}
	return err
}

func (m *mobileBackend) open(scheme, configJSON string) (uint64, error) {
	h, err := m.engine.Open(scheme, configJSON)
	if err != nil {
		return 0, mapMobileErr("open", err)
	}
	return uint64(h), nil
}

func (m *mobileBackend) closeHandle(handle uint64) {
	m.engine.CloseHandle(int64(handle))
}

func (m *mobileBackend) check(handle uint64) error {
	return mapMobileErr("check", m.engine.Check(int64(handle)))
}

func (m *mobileBackend) read(handle uint64, path string) ([]byte, error) {
	data, err := m.engine.Read(int64(handle), path)
	if err != nil {
		return nil, mapMobileErr("read", err)
	}
	if data == nil {
		return []byte{}, nil
	}
	return data, nil
}

func (m *mobileBackend) write(handle uint64, path string, data []byte) error {
	return mapMobileErr("write", m.engine.Write(int64(handle), path, data))
}

func (m *mobileBackend) writeIfNotExists(handle uint64, path string, data []byte) error {
	return mapMobileErr("write_if_not_exists", m.engine.WriteIfNotExists(int64(handle), path, data))
}

func (m *mobileBackend) deleteObj(handle uint64, path string) error {
	return mapMobileErr("delete", m.engine.Delete(int64(handle), path))
}

func (m *mobileBackend) list(handle uint64, prefix string) (string, error) {
	raw, err := m.engine.List(int64(handle), prefix)
	if err != nil {
		return "", mapMobileErr("list", err)
	}
	return raw, nil
}

func (m *mobileBackend) stat(handle uint64, path string) (string, error) {
	raw, err := m.engine.Stat(int64(handle), path)
	if err != nil {
		return "", mapMobileErr("stat", err)
	}
	return raw, nil
}
