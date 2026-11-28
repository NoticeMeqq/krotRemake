package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/xDarkOne/krot/internal/backup"
	"github.com/xDarkOne/krot/internal/clients"
	"github.com/xDarkOne/krot/internal/remote"
)

// BackupFile — копия узла на этом компьютере.
type BackupFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	At   string `json:"at"`
}

// BackupReport — итог «забрать и проверить».
type BackupReport struct {
	File    BackupFile `json:"file"`
	Files   int        `json:"files"`
	Modules []string   `json:"modules"`
	Missing []string   `json:"missing"`
}

func backupDir(node string) string { return filepath.Join(remote.StateDir(), "backups", node) }

func openBackupRoot(node string) (*os.Root, error) {
	if !filepath.IsLocal(node) || filepath.Base(node) != node || node == "." {
		return nil, fmt.Errorf("недопустимое имя узла %q", node)
	}
	state, err := os.OpenRoot(remote.StateDir())
	if err != nil {
		return nil, err
	}
	defer state.Close()
	backups, err := openBackupSubdir(state, "backups")
	if err != nil {
		return nil, err
	}
	defer backups.Close()
	return openBackupSubdir(backups, node)
}

func openBackupSubdir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, os.ErrPermission
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	dir, err := root.Stat(".")
	if err != nil || !os.SameFile(info, dir) {
		root.Close()
		return nil, os.ErrPermission
	}
	return root, nil
}

// Backups — копии узла, уже забранные на этот компьютер (новые сверху).
func (a *App) Backups(node string) ([]BackupFile, error) {
	root, err := openBackupRoot(node)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return listBackups(root, node)
}

func listBackups(root *os.Root, node string) ([]BackupFile, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	ents, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	type localFile struct {
		BackupFile
		created time.Time
	}
	var local []localFile
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".tar.gz.age") {
			continue
		}
		i, err := root.Lstat(e.Name())
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !i.Mode().IsRegular() {
			continue
		}
		created := i.ModTime()
		const stamp = "20060102-150405"
		s := strings.TrimSuffix(e.Name(), ".tar.gz.age")
		if len(s) >= len(stamp) {
			if t, err := time.ParseInLocation(stamp, s[len(s)-len(stamp):], time.Local); err == nil {
				created = t
			}
		}
		local = append(local, localFile{BackupFile{Path: filepath.Join(backupDir(node), e.Name()), Name: e.Name(),
			Size: i.Size(), At: i.ModTime().Format("02.01.2006 15:04")}, created})
	}
	sort.Slice(local, func(i, j int) bool {
		if local[i].created.Equal(local[j].created) {
			return local[i].Name > local[j].Name
		}
		return local[i].created.After(local[j].created)
	})
	var out []BackupFile
	for _, file := range local {
		out = append(out, file.BackupFile)
	}
	return out, nil
}

// DeleteOldBackups removes the confirmed local archives and keeps the newest.
func (a *App) DeleteOldBackups(node, keep string, confirmed []string) (int, error) {
	n, err := a.node(node)
	if err != nil {
		return 0, err
	}
	a.backupMu.Lock()
	defer a.backupMu.Unlock()

	root, err := openBackupRoot(n.Name)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	files, err := listBackups(root, n.Name)
	if err != nil {
		return 0, err
	}
	if len(files) < 2 || files[0].Name != keep || !slices.EqualFunc(files[1:], confirmed, func(file BackupFile, name string) bool {
		return file.Name == name
	}) {
		return 0, fmt.Errorf("список копий изменился. Обновите список и подтвердите удаление ещё раз")
	}
	for i, file := range files[1:] {
		if err := root.Remove(file.Name); err != nil {
			return i, fmt.Errorf("удалено %d из %d копий. Не удалось удалить %s: %w", i, len(confirmed), file.Name, err)
		}
	}
	return len(confirmed), nil
}

// PullBackup — забрать свежую копию узла, сверить sha256 и расшифровать ключом пульта.
func (a *App) PullBackup(node string) (BackupReport, error) {
	return a.backupReport(node, false)
}

// CreateBackup starts an on-demand backup, downloads it and checks it locally.
func (a *App) CreateBackup(node string) (BackupReport, error) {
	return a.backupReport(node, true)
}

func (a *App) backupReport(node string, create bool) (BackupReport, error) {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	n, err := a.node(node)
	if err != nil {
		return BackupReport{}, err
	}
	if create {
		a.mu.Lock()
		if a.updating || a.busy[n.Name] != "" {
			a.mu.Unlock()
			return BackupReport{}, fmt.Errorf("дождитесь завершения операции на узле %s", n.Name)
		}
		a.busy[n.Name] = "backup"
		a.mu.Unlock()
		defer func() { a.mu.Lock(); delete(a.busy, n.Name); a.mu.Unlock() }()
	}
	cl, err := remote.Dial(n)
	if err != nil {
		return BackupReport{}, err
	}
	pull := backup.Pull
	if create {
		pull = backup.CreateAndPull
	}
	p, err := pull(a.ctx, cl, backupDir(n.Name))
	cl.Close()
	if err != nil {
		return BackupReport{}, err
	}
	rep, err := backup.Verify(p, n.Role)
	if err != nil {
		return BackupReport{}, err
	}
	i, err := os.Stat(p)
	if err != nil {
		return BackupReport{}, err
	}
	return BackupReport{File: BackupFile{Path: p, Name: filepath.Base(p), Size: i.Size(), At: i.ModTime().Format("02.01.2006 15:04")},
		Files: rep.Files, Modules: rep.Modules, Missing: rep.Missing}, nil
}

// RestoreClients — вернуть клиентов на вход: подписка и Telegram из копии, AWG из хранилища.
// Ход — событиями "log".
func (a *App) RestoreClients(node, path string) error {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	n, err := a.node(node)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(filepath.Clean(path), filepath.Clean(backupDir(n.Name))) {
		return os.ErrPermission // только копии этого узла из папки пульта
	}
	log := func(s string) { runtime.EventsEmit(a.ctx, "log", s) }
	if data, err := backup.ReadFile(path, "etc/vpnkit/users.json"); err == nil {
		if err := clients.RestoreRegistry(a.ctx, n, data, log); err != nil {
			return err
		}
	} else {
		log("в копии нет реестра подписки — пропускаю")
	}
	sec, err := a.vault()
	if err != nil {
		return err
	}
	added, extra, err := clients.Resync(a.ctx, n, "", sec, log)
	if err != nil {
		log("AWG: " + err.Error())
		return nil
	}
	if len(added) == 0 {
		log("AWG: все пиры на месте")
	}
	if len(extra) > 0 {
		log("AWG: на узле есть пиры не из хранилища (не тронуты): " + strings.Join(extra, ", "))
	}
	return nil
}
