// Package main is the entry point for the backup-service CLI.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"time"

	"github.com/mikhail-angelov/backup-service/internal/backup"
	"github.com/mikhail-angelov/backup-service/internal/config"
	"github.com/mikhail-angelov/backup-service/internal/email"
	"github.com/mikhail-angelov/backup-service/internal/retention"
	"github.com/mikhail-angelov/backup-service/internal/s3"
	"github.com/mikhail-angelov/backup-service/internal/telegram"
	"github.com/spf13/cobra"
)

var cfgFile string

func main() {
	var rootCmd = &cobra.Command{Use: "backup-service"}

	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "config.yaml", "config file (default is config.yaml)")

	rootCmd.AddCommand(backupCmd())
	rootCmd.AddCommand(listCmd())
	rootCmd.AddCommand(restoreCmd())

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func backupCmd() *cobra.Command {
	var full bool
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Perform an immediate backup and rotate old ones",
		Run: func(_ *cobra.Command, _ []string) {
			cfg, err := config.LoadConfig(cfgFile)
			if err != nil {
				log.Fatalf("failed to load config: %v", err)
			}

			log.Println("Starting backup process...")
			if err := executeBackup(cfg, full); err != nil {
				log.Fatalf("Backup failed: %v", err)
			}
			log.Println("Backup process completed successfully")
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "Force a full backup")
	return cmd
}

func listCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List backups in S3",
		Run: func(_ *cobra.Command, _ []string) {
			cfg, err := config.LoadConfig(cfgFile)
			if err != nil {
				log.Fatalf("failed to load config: %v", err)
			}

			ctx := context.Background()
			s3Client, err := s3.NewClient(ctx, cfg.S3.Bucket, cfg.S3.Region, cfg.S3.Endpoint, cfg.S3.AccessKeyID, cfg.S3.SecretAccessKey, cfg.S3.Prefix)
			if err != nil {
				log.Fatalf("failed to create S3 client: %v", err)
			}

			backups, err := s3Client.ListBackups(ctx)
			if err != nil {
				log.Fatalf("failed to list backups: %v", err)
			}

			fmt.Println("Available backups:")
			for _, b := range backups {
				fmt.Println(b)
			}
		},
	}
}

func restoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restore [backup-key] [target-dir]",
		Short: "Restore a backup from S3 (applies Full + all Incrementals up to the key)",
		Args:  cobra.ExactArgs(2),
		Run: func(_ *cobra.Command, args []string) {
			key := args[0]
			targetDir := args[1]

			cfg, err := config.LoadConfig(cfgFile)
			if err != nil {
				log.Fatalf("failed to load config: %v", err)
			}

			ctx := context.Background()
			s3Client, err := s3.NewClient(ctx, cfg.S3.Bucket, cfg.S3.Region, cfg.S3.Endpoint, cfg.S3.AccessKeyID, cfg.S3.SecretAccessKey, cfg.S3.Prefix)
			if err != nil {
				log.Fatalf("failed to create S3 client: %v", err)
			}

			allBackups, err := s3Client.ListBackups(ctx)
			if err != nil {
				log.Fatalf("failed to list backups: %v", err)
			}

			target, ok := retention.Parse(key)
			if !ok {
				log.Fatalf("invalid backup key: %s", key)
			}
			var chain []string
			for _, file := range retention.Archives(allBackups, cfg.S3.Prefix, target.Name) {
				if file.Full {
					chain = nil
				}
				if file.Full || len(chain) > 0 {
					chain = append(chain, file.Key)
				}
				if file.Key == key {
					break
				}
			}
			if len(chain) == 0 || chain[len(chain)-1] != key {
				log.Fatalf("incomplete or missing chain for %s", key)
			}
			log.Printf("Found backup chain of %d files to restore", len(chain))
			dir, err := os.MkdirTemp("", "restore-")
			if err != nil {
				log.Fatal(err)
			}
			defer os.RemoveAll(dir)
			engine := backup.NewEngine(dir)

			for i, chainKey := range chain {
				log.Printf("[%d/%d] Restoring %s...", i+1, len(chain), chainKey)
				tempPath := filepath.Join(dir, filepath.Base(chainKey))
				if err := s3Client.DownloadFile(ctx, chainKey, tempPath); err != nil {
					log.Fatalf("failed to download %s: %v", chainKey, err)
				}

				extractPath := tempPath
				if filepath.Ext(tempPath) == ".gpg" {
					decryptedPath, err := engine.Decrypt(tempPath, cfg.Encryption.Passphrase)
					if err != nil {
						log.Fatalf("failed to decrypt %s: %v", tempPath, err)
					}
					_ = os.Remove(tempPath)
					extractPath = decryptedPath
				}

				untarCmd := exec.Command("tar", "-xzf", extractPath, "-C", targetDir) // #nosec G204
				if output, err := untarCmd.CombinedOutput(); err != nil {
					log.Fatalf("failed to extract: %v, output: %s", err, string(output))
				}
				_ = os.Remove(extractPath)
			}

			log.Println("Restore completed successfully")
		},
	}
}

func buildNotification(errs []error) (subject, msg string) {
	if len(errs) == 0 {
		return "Backup Completed Successfully", "✅ Backup completed successfully"
	}
	msg = "❌ Backup Failed:\n"
	for _, e := range errs {
		msg += fmt.Sprintf("- %v\n", e)
	}
	return "Backup Failed", msg
}

func executeBackup(cfg *config.Config, forceFull bool) error {
	ctx := context.Background()
	cache, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf("locate snapshot directory: %w", err)
	}
	state := filepath.Join(cache, "backup-service")
	if err = os.MkdirAll(state, 0o700); err != nil {
		return fmt.Errorf("snapshot directory: %w", err)
	}
	s3Client, err := s3.NewClient(ctx, cfg.S3.Bucket, cfg.S3.Region, cfg.S3.Endpoint, cfg.S3.AccessKeyID, cfg.S3.SecretAccessKey, cfg.S3.Prefix)
	if err != nil {
		return fmt.Errorf("failed to create S3 client: %w", err)
	}

	existingBackups, err := s3Client.ListBackups(ctx)
	if err != nil {
		return fmt.Errorf("list existing backups: %w", err)
	}

	retentionManager := retention.NewManager(s3Client, cfg.Retention.Daily, cfg.Retention.Monthly)
	tgClient := telegram.NewClient(cfg.Telegram.BotToken, cfg.Telegram.ChatID)
	emailClient := email.NewClient(cfg.Email.SMTPHost, cfg.Email.SMTPPort, cfg.Email.From, cfg.Email.Username, cfg.Email.Password, cfg.Email.To)

	var errs []error
	for _, b := range cfg.Backups {
		files := retention.Archives(existingBackups, cfg.S3.Prefix, b.Name)
		uploaded, err := backupSet(ctx, cfg, s3Client, b, state, files, forceFull)
		if err != nil {
			errs = append(errs, fmt.Errorf("backup %s failed: %w", b.Name, err))
			continue
		}
		if err := retentionManager.Rotate(ctx, cfg.S3.Prefix, b.Name, uploaded, cfg.Retention.Enabled); err != nil {
			errs = append(errs, fmt.Errorf("retention %s failed: %w", b.Name, err))
		}
	}

	// Send notifications
	subject, msg := buildNotification(errs)
	if cfg.Telegram.Enabled {
		if err := tgClient.SendMessage(msg); err != nil {
			log.Printf("Warning: failed to send Telegram notification: %v", err)
		}
	}
	if cfg.Email.Enabled {
		if err := emailClient.SendMessage(subject, msg); err != nil {
			log.Printf("Warning: failed to send email notification: %v", err)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("completed with errors: %v", errs)
	}

	return nil
}

// Only reuse a snapshot paired with the latest successful object in S3.
func backupSet(ctx context.Context, cfg *config.Config, client *s3.Client, set config.BackupSet, state string, files []retention.Archive, full bool) (string, error) {
	dir, err := os.MkdirTemp(state, "work-")
	if err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	defer os.RemoveAll(dir)
	engine := backup.NewEngine(dir)
	snapshot := filepath.Join(dir, "next.snar")
	var previous string
	if len(files) > 0 {
		previous = filepath.Join(state, filepath.Base(files[len(files)-1].Key)+".snar")
	}
	month := time.Now().Format("200601")
	hasFull := false
	for _, file := range files {
		if file.Full && file.Timestamp[:6] == month {
			hasFull = true
		}
	}
	full = full || !hasFull
	if !full {
		data, readErr := os.ReadFile(previous) // #nosec G304
		if readErr != nil || len(data) == 0 {
			full = true
		} else if err = os.WriteFile(snapshot, data, 0o600); err != nil { // #nosec G703 -- fixed name in our private workspace
			return "", fmt.Errorf("stage snapshot: %w", err)
		}
	}
	log.Printf("Backing up %s (full=%t)", set.Name, full)
	archive, err := engine.CreateArchive(set, snapshot, full)
	if err != nil {
		return "", fmt.Errorf("archive: %w", err)
	}
	if cfg.Encryption.Enabled {
		archive, err = engine.Encrypt(archive, cfg.Encryption.Passphrase)
		if err != nil {
			return "", fmt.Errorf("encrypt: %w", err)
		}
	}
	info, err := os.Stat(archive)
	if err != nil {
		return "", fmt.Errorf("archive size: %w", err)
	}
	if err := client.UploadFile(ctx, archive); err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	name := filepath.Base(archive)
	next := filepath.Join(state, name+".snar")
	if err := os.Rename(snapshot, next); err != nil {
		return "", fmt.Errorf("save snapshot: %w", err)
	}
	if previous != "" && previous != next {
		_ = os.Remove(previous)
	}
	log.Printf("Uploaded %s (%d bytes)", name, info.Size())
	return name, nil
}
