// Package retention manages independent chains of full and incremental backups.
package retention

import (
	"context"
	"fmt"
	"log"
	"path"
	"regexp"
	"sort"
	"time"

	"github.com/mikhail-angelov/backup-service/internal/s3"
)

var archivePattern = regexp.MustCompile(`^(.+)_(\d{14})\.(full|inc)\.tar\.gz(\.gpg)?$`)

// Archive is a recognized object in one backup set.
type Archive struct {
	Key, Name, Timestamp string
	Full                 bool
}

// Parse accepts only the service's dated archive names.
func Parse(key string) (Archive, bool) {
	parts := archivePattern.FindStringSubmatch(path.Base(key))
	if parts == nil {
		return Archive{}, false
	}
	if _, err := time.Parse("20060102150405", parts[2]); err != nil {
		return Archive{}, false
	}
	return Archive{Key: key, Name: parts[1], Timestamp: parts[2], Full: parts[3] == "full"}, true
}

// Archives selects a single set directly under prefix, oldest first.
func Archives(keys []string, prefix, name string) []Archive {
	var files []Archive
	for _, key := range keys {
		a, ok := Parse(key)
		if ok && a.Name == name && path.Join(prefix, path.Base(key)) == key {
			files = append(files, a)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Timestamp < files[j].Timestamp })
	return files
}

// Manager handles the retention and rotation of backups.
type Manager struct {
	s3Client       *s3.Client
	daily, monthly int
}

// NewManager creates a manager with the configured retention policy.
func NewManager(client *s3.Client, daily, monthly int) *Manager {
	return &Manager{s3Client: client, daily: daily, monthly: monthly}
}

// Walk backwards to include every dependency of each retained restore point.
func (m *Manager) expired(files []Archive) []string {
	if len(files) == 0 || m.daily < 1 || m.monthly < 0 {
		return nil
	}
	current := files[len(files)-1].Timestamp[:6]
	days, months := map[string]bool{}, map[string]bool{}
	needBase := false
	var expired []string
	for i := len(files) - 1; i >= 0; i-- {
		a := files[i]
		day, month := a.Timestamp[:8], a.Timestamp[:6]
		if len(days) < m.daily && !days[day] {
			days[day] = true
			needBase = true
		}
		keepMonthly := a.Full && month != current && len(months) < m.monthly && !months[month]
		if keepMonthly {
			months[month] = true
		}
		if !needBase && !keepMonthly {
			expired = append(expired, a.Key)
		}
		if a.Full {
			needBase = false
		}
	}
	if needBase {
		return nil
	}
	return expired
}

// Rotate previews or removes expired objects after a successful backup.
func (m *Manager) Rotate(ctx context.Context, prefix, name, uploaded string, enabled bool) error {
	keys, err := m.s3Client.ListBackups(ctx)
	if err != nil {
		return fmt.Errorf("list for rotation: %w", err)
	}
	files := Archives(keys, prefix, name)
	if len(files) == 0 || files[len(files)-1].Key != path.Join(prefix, uploaded) {
		return fmt.Errorf("latest backup does not match %s, skipping rotation", uploaded)
	}
	expired := m.expired(files)
	log.Printf("Retention %s: %d archives, %d expired, deletion enabled=%t", name, len(files), len(expired), enabled)
	if !enabled {
		return nil
	}
	for _, key := range expired {
		if err := m.s3Client.DeleteFile(ctx, key); err != nil {
			return fmt.Errorf("delete %s: %w", key, err)
		}
	}
	return nil
}
