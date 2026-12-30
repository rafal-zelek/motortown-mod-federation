package commands

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path"
	goruntime "runtime"
	"strings"

	"github.com/rafal-zelek/motortown-mod-federation/internal/gameexe"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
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

// program returns what the profile's target starts.
func (p *profile) program() (gameexe.Program, error) {
	return gameexe.For(p.project.Target.Kind())
}

// checkRoot refuses a game folder that belongs to the other target.
func (p *profile) checkRoot() error {
	program, err := p.program()
	if err != nil {
		return err
	}
	return program.CheckRoot(p.target.Root)
}

// gameTarget is the declared target together with the build of the client in
// its folder.
func (p *profile) gameTarget() (manifest.Target, error) {
	target := p.project.Target
	target.Type = target.Kind()
	if target.Type != manifest.Client {
		return target, nil
	}
	program, err := p.program()
	if err != nil {
		return target, err
	}
	target.ClientEXESHA256, err = program.SHA256(p.target.Root)
	return target, err
}

// ProgramError means that UE4SS cannot start in the game's program.
type ProgramError struct{ error }

func (e *ProgramError) Unwrap() error { return e.error }

// checkProgram refuses runtime files that cannot start in the game's program.
// Without that program there is nothing to check.
func (p *profile) checkProgram(files map[string][]byte) error {
	program, err := p.program()
	if err != nil {
		return err
	}
	if present, err := program.Present(p.target.Root); err != nil || !present {
		return err
	}
	signatures := make(map[string][]byte)
	for name, data := range files {
		if script, ok := strings.CutPrefix(name, signaturePrefix); ok {
			signatures[script] = data
		}
	}
	if err := program.Check(p.target.Root, signatures); err != nil {
		return &ProgramError{err}
	}
	return nil
}

// checkInstalledProgram repeats checkProgram for the installed files, because a
// game update can replace the program under an unchanged installation.
func (p *profile) checkInstalledProgram(index ownership.Index) error {
	files := make(map[string][]byte)
	for _, name := range runtimeFiles(index) {
		if strings.HasPrefix(name, signaturePrefix) {
			data, _, err := readSmallFile(p.target.Root, name)
			if err != nil {
				return err
			}
			files[name] = data
		}
	}
	return p.checkProgram(files)
}

// loaderProblems reports whether UE4SS started since the last install. A game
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
		s.printf("%s is missing or older than the last install: the game was not started since, or it did not load UE4SS\n", ue4ssLog)
	} else if bytes.Contains(data, []byte("AOB scans could not be completed")) {
		problems = append(problems, ue4ssLog+": UE4SS does not know this game version (AOB scans could not be completed), so no mod runs")
	}
	return problems, nil
}
