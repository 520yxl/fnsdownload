package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// CleanupUninstall removes private application state, never download directories.
// It runs only after the package lifecycle script has stopped this application.
func CleanupUninstall(pkgvar, home string) error {
	root, err := uninstallRoot(pkgvar, "@appdata")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	roots := []string{root}
	if home != "" {
		h, err := filepath.EvalSymlinks(home)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && !withinDirectory(root, h) {
			if filepath.Base(h) != "com.download.moxyis" || (filepath.Base(filepath.Dir(h)) != "@apphome" && filepath.Clean(filepath.Dir(h)) != "/home") {
				return errors.New("拒绝清理无法确认归属的应用 HOME")
			}
			roots = append(roots, h)
		}
	}
	protected, err := uninstallDownloadPaths(root)
	if err != nil {
		return fmt.Errorf("无法确认下载目录，已取消数据清理：%w", err)
	}
	var plans [][]string
	for _, r := range roots {
		plan, err := uninstallRemovalPlan(r, protected)
		if err != nil {
			return err
		}
		plans = append(plans, plan)
	}
	// Keep each instance lock held throughout cleanup; no engine may still be running.
	unlock, err := lockUninstallEngines(root)
	if err != nil {
		return err
	}
	defer unlock()
	for i, plan := range plans {
		for j := len(plan) - 1; j >= 0; j-- {
			path := plan[j]
			parent, err := filepath.EvalSymlinks(filepath.Dir(path))
			if err != nil || !withinDirectory(roots[i], parent) {
				return errors.New("清理路径发生变化，已停止卸载清理")
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("清理应用数据失败：%w", err)
			}
		}
		// fnOS owns the parent directory. An empty package root may be removed by fnOS.
		_ = os.Remove(roots[i])
	}
	return nil
}

func uninstallRoot(path, parent string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("拒绝清理非绝对路径")
	}
	r, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	volume := filepath.Dir(filepath.Dir(r))
	if filepath.Base(r) != "com.download.moxyis" || filepath.Base(filepath.Dir(r)) != parent || !regexp.MustCompile(`^vol[0-9]+$`).MatchString(filepath.Base(volume)) {
		return "", errors.New("拒绝清理非本应用的数据目录")
	}
	return r, nil
}

func uninstallDownloadPaths(root string) ([]string, error) {
	// Historical releases stored downloads alongside private state. Keep those in place.
	paths := []string{filepath.Join(root,"data","downloads","Ark-ED2K"),filepath.Join(root, "data", "downloads"), filepath.Join(root, "downloads")}
	settings := filepath.Join(root, "data", "settings.json")
	if data, err := os.ReadFile(settings); err == nil {
		var v struct {
			Directory string `json:"directory"`
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		if v.Directory != "" {
			paths = append(paths, v.Directory)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	database := filepath.Join(root, "data", "tasks.db")
	if _, err := os.Stat(database); err == nil {
		dbPath := filepath.ToSlash(database)
		if filepath.VolumeName(database) != "" {
			dbPath = "/" + dbPath
		}
		u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro"}
		db, err := sql.Open("sqlite", u.String())
		if err != nil {
			return nil, err
		}
		defer db.Close()
		rows, err := db.QueryContext(context.Background(), "SELECT payload FROM download_tasks")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var b []byte
			if err := rows.Scan(&b); err != nil {
				return nil, err
			}
			var task struct {
				Directory    string `json:"directory"`
				FallbackRoot string `json:"fallback_root"`
			}
			if err := json.Unmarshal(b, &task); err != nil {
				return nil, err
			}
			for _, p := range []string{task.Directory, task.FallbackRoot} {
				if p != "" {
					paths = append(paths, p)
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var result []string
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "\x00\r\n") {
			return nil, errors.New("下载目录记录无效")
		}
		p = filepath.Clean(p)
		if real, err := filepath.EvalSymlinks(p); err == nil {
			result = append(result, p, real)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return result, nil
}

func uninstallRemovalPlan(root string, protected []string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	device := uninstallDevice(info)
	mounts, err := uninstallMounts()
	if err != nil {
		return nil, err
	}
	var plan []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		for _, p := range protected {
			if withinDirectory(p, path) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() && (uninstallDevice(info) != device || mounts[path]) {
			return errors.New("应用数据中存在额外挂载点，拒绝跨文件系统清理")
		}
		for _, p := range protected {
			if withinDirectory(path, p) {
				return nil
			}
		}
		plan = append(plan, path)
		return nil
	})
	return plan, err
}

