# Go Backup Service 🚀

A robust, production-ready backup service written in Go. It performs smart full/incremental backups of specified folders, encrypts them, and uploads them to S3 (or S3-compatible storage) with an automated retention policy.

## Features

- **Smart Full/Incremental Strategy**: Automatically identifies if a full backup is needed (e.g., at the start of each month) or creates an incremental slice using GNU `tar` snapshots.
- **Automatic Chained Restore**: The tool automatically reconstructs the full state by identifying and applying the base full backup and all subsequent incremental slices in order.
- **S3 Integration**: Works with AWS S3, MinIO, and other S3-compatible providers.
- **Rotation Policy**: Keeps the latest restore point for each of 10 backup days per set, their complete chains, and one full backup from a prior month.
- **GPG Encryption**: 🔐 Symmetric encryption with a passphrase for secure storage.
- **Telegram Notifications**: 🤖 Get status alerts directly in your Telegram chat (success/failure details).
- **Email Notifications**: 📧 Send backup results via SMTP with STARTTLS support (port 587).
- **Simple Deployment**: No complex daemon; runs via standard system `cron`.
- **Remote Management**: A powerful `Makefile` for one-command deployment and remote control.

## Prerequisites

- **Go**: 1.25 or higher
- **sqlite3 CLI** for sets with live SQLite databases
- **GNU tar**: Required for incremental backup support
- **GPG**: Required for encryption
- **S3 Bucket**: A bucket where backups will be stored

## How backups run

Install the daily job from `configs/crontab.example` once. Cron runs it at 01:00 server time (04:00 Moscow time on a UTC host). The service starts a new full backup each month and whenever the latest archive has no matching local tar snapshot. Run as the same user each day. Snapshot files live in the user cache under `backup-service/` and advance only after S3 confirms the upload.

List live SQLite databases by absolute path in `sqlite`. The service uses SQLite's online backup API for each file and archives the snapshots at their original paths. Allow disk space for the snapshots and both the compressed and encrypted archive. Each database is consistent individually.

Rotation runs separately after each successful upload. With `retention.enabled: false`, the log reports how many objects would expire. Enable deletion only after checking a restore. The daily count covers distinct successful days. Monthly retention keeps the latest full archive in each of the configured number of preceding months with full backups. Required incremental chains can increase the object count.

## Configuration

The service uses a YAML configuration file. See the [template](configs/config.yaml.template) for details.

```yaml
s3:
  bucket: "my-backups"
  region: "us-east-1"
  access_key_id: "..."
  secret_access_key: "..."
  prefix: "server1/"

backups:
  - name: "web-app"
    folders: ["/var/www/html"]
    exclude: ["node_modules"]
    sqlite: ["/var/www/html/app.db"]

retention:
  enabled: false
  daily: 10
  monthly: 1

encryption:
  enabled: true
  passphrase: "your-secret-key"

telegram:
  enabled: true
  bot_token: "..."
  chat_id: "..."

email:
  enabled: true
  smtp_host: "smtp.example.com"
  smtp_port: "587"
  from: "no-reply@example.com"
  to:
    - "admin@example.com"
  username: "..."
  password: "..."
```

## Makefile Commands

The project includes a robust `Makefile` for both local development and remote server management.

### Remote Server Management
Run these on your local machine to control the remote server (requires `SSH_USER` and `SSH_HOST` in `.env` or `Makefile`):

- `make deploy`: Build specifically for Linux (amd64) and push binary + configs to the server.
- `make backup`: Trigger a remote backup (auto full/incremental).
- `make backup-full`: Force a remote full backup.
- `make list`: List all backups currently in S3.
- `make restore`: Restore the **latest** state for all backup sets on the server.
- `make restore TAG=path/to/backup`: Restore a specific backup chain on the server.
- `make logs`: Stream remote application logs.

### Local Utilities
- `make restore-local`: Downloads and reconstructs the latest state from S3 into a local `./tmp` folder for verification.
- `make lint`: Run `golangci-lint` with production-ready settings.
- `make test`: Run all Go unit tests.

## Usage

### Local Development

```bash
# Build the binary
go build -o backup-service ./cmd/backup-service

# Run a backup manually
./backup-service backup --config=config.yaml

# Restore a backup (this will automatically find the full backup chain)
./backup-service restore "server1/web-app_20251228.inc.tar.gz.gpg" ./target-dir
```

## License

MIT
