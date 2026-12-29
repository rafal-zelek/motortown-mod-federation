package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
)

const maxSecretSize = 1 << 20
const maxSecretConfigSize = 16 << 20

type secretDocument struct {
	path, absolute, originalHash string
	doc                          *ownership.SharedFile
}

func secretFiles(p *profile, existing, next ownership.Index) ([]install.MetadataFile, error) {
	documents := make(map[string]*secretDocument)
	for _, binding := range slices.Sorted(maps.Keys(p.project.Secrets)) {
		path, pointer, ok := strings.Cut(binding, "#")
		if !ok || !strings.HasPrefix(pointer, "/") || !strings.EqualFold(filepath.Ext(path), ".json") {
			return nil, fmt.Errorf("secret binding %q must be a relative JSON file and JSON pointer", binding)
		}
		if err := ownership.ValidatePath(path); err != nil {
			return nil, err
		}
		folded := ownership.Fold(path)
		for _, index := range []ownership.Index{existing, next} {
			for _, claim := range index.Claims {
				owned := ownership.Fold(claim.Path)
				if owned == folded || strings.HasPrefix(folded, owned+"/") || strings.HasPrefix(owned, folded+"/") {
					return nil, fmt.Errorf("secret file %q overlaps ownership by %s", path, claim.Package)
				}
			}
		}
		document := documents[folded]
		if document == nil {
			absolute, err := ownership.SafePath(p.target.Root, path)
			if err != nil {
				return nil, err
			}
			if absolute == p.projectPath || absolute == p.lockPath || absolute == p.ownershipPath {
				return nil, fmt.Errorf("secret binding %q overlaps profile metadata", binding)
			}
			original, err := readRegular(absolute, maxSecretConfigSize)
			var originalHash string
			switch {
			case errors.Is(err, os.ErrNotExist):
			case err != nil:
				return nil, fmt.Errorf("cannot safely read secret destination %q", path)
			default:
				originalHash = hash(original)
			}
			doc, err := ownership.ParseShared(ownership.JSONKeys, original)
			clear(original)
			if err != nil {
				return nil, fmt.Errorf("secret destination %q contains invalid JSON", path)
			}
			document = &secretDocument{path: path, absolute: absolute, originalHash: originalHash, doc: doc}
			documents[folded] = document
		}
		if document.path != path {
			return nil, fmt.Errorf("secret destination %q collides with %q", path, document.path)
		}
		current, present, err := document.doc.Get(pointer)
		if err != nil {
			return nil, fmt.Errorf("invalid secret destination %q", binding)
		}
		if present && !bytes.Equal(current, []byte("null")) && !bytes.HasPrefix(current, []byte{'"'}) {
			clear(current)
			return nil, fmt.Errorf("secret destination %q must be a JSON string or null", binding)
		}
		clear(current)
		value, err := secretValue(p.project.Secrets[binding])
		if err != nil {
			return nil, fmt.Errorf("secret binding %q: %w", binding, err)
		}
		encoded, err := json.Marshal(string(value))
		clear(value)
		if err != nil {
			return nil, fmt.Errorf("secret %q cannot be encoded", binding)
		}
		err = document.doc.Set(pointer, encoded, true)
		clear(encoded)
		if err != nil {
			return nil, fmt.Errorf("invalid secret destination %q", binding)
		}
	}
	var files []install.MetadataFile
	for _, name := range slices.Sorted(maps.Keys(documents)) {
		document := documents[name]
		data, err := document.doc.Bytes()
		if err != nil {
			clearMetadata(files)
			return nil, fmt.Errorf("secret destination %q cannot be encoded", document.path)
		}
		files = append(files, install.MetadataFile{Path: document.absolute, Data: data, ExpectedSHA256: &document.originalHash})
	}
	return files, nil
}

func clearMetadata(files []install.MetadataFile) {
	for _, file := range files {
		clear(file.Data)
	}
}

func secretValue(reference string) ([]byte, error) {
	kind, source, _ := strings.Cut(reference, ":")
	var data []byte
	switch kind {
	case "env":
		value, ok := os.LookupEnv(source)
		if !ok {
			return nil, errors.New("secret environment variable is unavailable")
		}
		data = []byte(value)
	case "file":
		if runtime.GOOS == "windows" && len(source) >= 4 && source[0] == '/' && source[2:4] == ":/" {
			source = source[1:]
		}
		source = filepath.FromSlash(source)
		if !filepath.IsAbs(source) {
			return nil, errors.New("secret source requires an absolute file path")
		}
		content, err := readRegular(source, maxSecretSize)
		if err != nil {
			return nil, errors.New("cannot read secret source file")
		}
		data = bytes.TrimRight(content, "\r\n")
		clear(content[len(data):])
	default:
		return nil, errors.New("unsupported secret reference")
	}
	if len(data) == 0 || len(data) > maxSecretSize || !utf8.Valid(data) {
		clear(data)
		return nil, errors.New("secret must be nonempty UTF-8 within the size limit")
	}
	return data, nil
}

func readRegular(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected a regular file within the size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, errors.New("cannot read file within the size limit")
	}
	return data, nil
}
