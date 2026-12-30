package modsui

import (
	"os/exec"
	"runtime"
)

// OpenURL shows a page in the default browser. No shell reads the address.
func OpenURL(address string) error {
	switch runtime.GOOS {
	case "windows":
		return start("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		return start("open", address)
	}
	return start("xdg-open", address)
}

func openFolder(path string) error {
	switch runtime.GOOS {
	case "windows":
		return start("explorer.exe", path)
	case "darwin":
		return start("open", path)
	}
	return start("xdg-open", path)
}

func start(name string, args ...string) error {
	command := exec.Command(name, args...)
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}
