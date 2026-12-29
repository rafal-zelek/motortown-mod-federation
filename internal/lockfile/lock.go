// Package lockfile reads and writes exact resolution metadata.
package lockfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

type Lock = manifest.Lock

func Encode(lock Lock) ([]byte, error) {
	data, err := toml.Marshal(lock)
	if err != nil {
		return nil, err
	}
	_, err = Decode(data)
	return data, err
}

func Decode(data []byte) (Lock, error) {
	return manifest.ParseLock(data)
}

func WriteAtomic(path string, lock Lock) error {
	data, err := Encode(lock)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".mtpm-lock-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil && !errors.Is(err, fs.ErrInvalid) {
		return err
	}
	return nil
}
