package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	goruntime "runtime"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/runtimevendor"
)

const signaturePrefix = runtimePrefix + "UE4SS_Signatures/"

// loaderDLL returns the DLL beside the game's program that starts UE4SS.
func loaderDLL(files []string) string {
	for _, name := range files {
		if path.Dir(name) == runtimevendor.Win64Path && path.Ext(name) == ".dll" {
			return path.Base(name)
		}
	}
	return ""
}

func runtimeFiles(index ownership.Index) []string {
	var files []string
	for _, claim := range index.Claims {
		if claim.Package == runtimePackageID && claim.Kind == ownership.File {
			files = append(files, claim.Path)
		}
	}
	return files
}

// checkServer refuses runtime files that cannot start in the dedicated server
// at root. Without that server there is nothing to check.
func checkServer(root string, files map[string][]byte) error {
	if present, err := gameexe.HasServer(root); err != nil || !present {
		return err
	}
	var names []string
	signatures := make(map[string][]byte)
	for name, data := range files {
		names = append(names, name)
		if script, ok := strings.CutPrefix(name, signaturePrefix); ok {
			signatures[script] = data
		}
	}
	return gameexe.CheckServer(root, loaderDLL(names), signatures)
}

// checkInstalledServer repeats checkServer for the installed files, because a
// game update can replace the program under an unchanged installation.
func checkInstalledServer(root string, index ownership.Index) error {
	files := make(map[string][]byte)
	for _, name := range runtimeFiles(index) {
		files[name] = nil
		if strings.HasPrefix(name, signaturePrefix) {
			data, _, err := readSmallFile(root, name)
			if err != nil {
				return err
			}
			files[name] = data
		}
	}
	err := checkServer(root, files)
	if err != nil && loaderDLL(runtimeFiles(index)) != runtimevendor.ServerProxy {
		return fmt.Errorf("%w\nThe mods were installed before the server program was there. Run mtpm install without --locked once", err)
	}
	return err
}

// loaderProblems reports whether UE4SS started since the last install. A server
// that was not started yet is not a problem.
func (s Service) loaderProblems(p *profile, index ownership.Index) ([]string, error) {
	dll := loaderDLL(runtimeFiles(index))
	if dll == "" {
		return nil, nil
	}
	if goruntime.GOOS == "linux" {
		s.printf("Wine needs WINEDLLOVERRIDES to include %s=n,b\n", strings.TrimSuffix(dll, ".dll"))
	}
	installed, err := os.Stat(p.ownershipPath)
	if err != nil {
		return nil, err
	}
	// read returns the start of a log, or nil if it is missing or older than
	// the install.
	read := func(name string) ([]byte, error) {
		filename, err := ownership.SafePath(p.target.Root, name)
		if err != nil {
			return nil, err
		}
		file, err := os.Open(filename)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if info, err := file.Stat(); err != nil || info.ModTime().Before(installed.ModTime()) {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(file, 1<<20))
		return append([]byte{}, data...), err
	}
	var problems []string
	const loaderLog, ue4ssLog = runtimevendor.Win64Path + "/mtmod-loader.log", runtimePrefix + "UE4SS.log"
	data, err := read(loaderLog)
	if err != nil {
		return nil, err
	}
	if data != nil {
		problems = append(problems, loaderLog+": "+strings.Join(strings.Fields(string(data)), " "))
	}
	data, err = read(ue4ssLog)
	if err != nil {
		return nil, err
	}
	if data == nil {
		s.printf("%s is missing or older than the last install: the server was not started since, or it did not load UE4SS\n", ue4ssLog)
	} else if bytes.Contains(data, []byte("AOB scans could not be completed")) {
		problems = append(problems, ue4ssLog+": UE4SS does not know this game version (AOB scans could not be completed), so no mod runs")
	}
	return problems, nil
}
