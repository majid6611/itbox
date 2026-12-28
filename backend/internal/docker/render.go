package docker

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const overrideFile = "docker-compose.override.yaml"

// RenderCompose publishes the Compose file and its environment as a pair.
// The caller holds the module lifecycle lock. Keep staging on the same disk
// so a failed write or a process exit never exposes a half-written project.
func RenderCompose(catalogDir, composeFile, dataDir string, env map[string]string, override ...string) (string, error) {
	parent := filepath.Dir(dataDir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", fmt.Errorf("create project parent: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".render-*")
	if err != nil {
		return "", fmt.Errorf("stage module configuration: %w", err)
	}
	// After exchange this path holds the previous generated files. Never
	// recursively delete a directory that may have been modified externally.
	defer func() {
		os.Remove(filepath.Join(stage, "docker-compose.yaml"))
		os.Remove(filepath.Join(stage, overrideFile))
		os.Remove(filepath.Join(stage, ".env"))
		os.Remove(stage)
	}()
	src, err := os.Open(filepath.Join(catalogDir, composeFile))
	if err != nil {
		return "", fmt.Errorf("open compose file: %w", err)
	}
	defer src.Close()
	err = writeRendered(filepath.Join(stage, "docker-compose.yaml"), func(w io.Writer) error {
		_, err := io.Copy(w, src)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("stage compose file: %w", err)
	}
	err = writeRendered(filepath.Join(stage, ".env"), func(w io.Writer) error {
		for k, v := range env {
			if _, err := fmt.Fprintf(w, "%s=%s\n", k, v); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("stage module settings: %w", err)
	}
	if extra := strings.Join(override, ""); extra != "" {
		err = writeRendered(filepath.Join(stage, overrideFile), func(w io.Writer) error {
			_, err := io.WriteString(w, extra)
			return err
		})
		if err != nil {
			return "", fmt.Errorf("stage compose additions: %w", err)
		}
	}
	flags := uint(unix.RENAME_NOREPLACE)
	entries, err := os.ReadDir(dataDir)
	if err == nil {
		info, err := os.Lstat(dataDir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("expected a project directory at %s", dataDir)
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || (e.Name() != ".env" && e.Name() != "docker-compose.yaml" && e.Name() != overrideFile) {
				return "", fmt.Errorf("unexpected file in module directory: %s. Move it outside the directory before retrying", e.Name())
			}
		}
		flags = unix.RENAME_EXCHANGE
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("read module directory: %w", err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dataDir, flags); err != nil {
		return "", fmt.Errorf("publish module configuration: %w", err)
	}
	return dataDir, nil
}

func writeRendered(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
