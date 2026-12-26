// Package backup handles the creation and management of backup archives.
package backup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mikhail-angelov/backup-service/internal/config"
)

// Engine handles the creation and management of backup archives.
type Engine struct {
	TempDir string
}

// NewEngine creates a new backup engine with a temporary directory workspace.
func NewEngine(tempDir string) *Engine {
	return &Engine{TempDir: tempDir}
}

// CreateArchive works in a private directory with a disposable copy of the tar state.
func (e *Engine) CreateArchive(set config.BackupSet, snapshot string, full bool) (string, error) {
	kind := "inc"
	if full {
		kind = "full"
	}
	name := fmt.Sprintf("%s_%s.%s.tar.gz", set.Name, time.Now().Format("20060102150405"), kind)
	archive := filepath.Join(e.TempDir, name)
	args := []string{"-czf", archive, "--listed-incremental", snapshot}
	for _, pattern := range set.Exclude {
		args = append(args, "--exclude", pattern)
	}
	// Absolute exclusions apply to live files only. Staged copies use relative paths.
	for _, db := range set.SQLite {
		if err := e.snapshotSQLite(db); err != nil {
			return "", fmt.Errorf("snapshot %s: %w", db, err)
		}
		args = append(args, "--exclude", db, "--exclude", db+"-wal", "--exclude", db+"-shm", "--exclude", db+"-journal")
	}
	for _, folder := range set.Folders {
		abs, err := filepath.Abs(folder)
		if err != nil {
			return "", fmt.Errorf("resolve folder: %w", err)
		}
		args = append(args, abs)
	}
	for _, db := range set.SQLite {
		args = append(args, db[1:])
	}
	cmd := exec.Command("tar", args...) // #nosec G204
	cmd.Dir = e.TempDir
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("tar failed: %w, output: %s", err, output)
	}
	return archive, nil
}

func (e *Engine) snapshotSQLite(db string) error {
	if !filepath.IsAbs(db) || filepath.Clean(db) != db {
		return fmt.Errorf("expected a clean absolute path")
	}
	info, err := os.Stat(db)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	dest := filepath.Join(e.TempDir, db)
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	cmd := exec.Command("sqlite3", "-batch", "-bail", "-readonly", db, ".timeout 10000", fmt.Sprintf(".backup %q", dest)) // #nosec G204
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sqlite3: %w, output: %s", err, output)
	}
	if err := os.Chmod(dest, info.Mode().Perm()); err != nil { // #nosec G302
		return fmt.Errorf("preserve permissions: %w", err)
	}
	return nil
}

// Encrypt encrypts a file using GPG symmetric encryption with a passphrase.
func (e *Engine) Encrypt(filePath, passphrase string) (string, error) {
	encryptedPath := filePath + ".gpg"
	cmd := exec.Command("gpg", "--batch", "--yes", "--passphrase", passphrase, "--symmetric", "--output", encryptedPath, filePath) // #nosec G204
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("gpg encryption failed: %w, output: %s", err, string(output))
	}
	return encryptedPath, nil
}

// Decrypt decrypts a GPG-encrypted file using a symmetric passphrase.
func (e *Engine) Decrypt(filePath, passphrase string) (string, error) {
	decryptedPath := filePath[:len(filePath)-4]                                                                                  // remove .gpg
	cmd := exec.Command("gpg", "--batch", "--yes", "--passphrase", passphrase, "--decrypt", "--output", decryptedPath, filePath) // #nosec G204
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("gpg decryption failed: %w, output: %s", err, string(output))
	}
	return decryptedPath, nil
}
