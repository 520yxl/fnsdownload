//go:build linux

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func uninstallDevice(info os.FileInfo) uint64 { return uint64(info.Sys().(*syscall.Stat_t).Dev) }
func uninstallMounts() (map[string]bool, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	mounts := map[string]bool{}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 {
			mounts[unescape.Replace(fields[4])] = true
		}
	}
	return mounts, nil
}
func lockUninstallEngines(root string) (func(), error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	owned := map[string]bool{filepath.Join(filepath.Dir(exe), "amule", "amuled"): true, filepath.Join(filepath.Dir(exe), "amule", "amuleapi"): true, exe: true, filepath.Join(filepath.Dir(exe), "aria2", "aria2c"): true, filepath.Join(filepath.Dir(exe), "qbittorrent", "qbittorrent-nox"): true}
	for _, process := range processes {
		pid, err := strconv.Atoi(process.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		actual, err := os.Readlink(filepath.Join("/proc", process.Name(), "exe"))
		if err == nil && owned[strings.TrimSuffix(actual, " (deleted)")] {
			return nil, errors.New("本应用进程尚未完全退出，未清理数据，请稍后重试卸载")
		}
	}
	var files []*os.File
	unlock := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	for _, name := range []string{"aria2", "qbittorrent", "amule"} {
		path := filepath.Join(root, "data", name, "instance.lock")
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !withinDirectory(root, parent) {
			unlock()
			return nil, errors.New("引擎状态目录归属无法确认，拒绝清理")
		}
		fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOFOLLOW, 0)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			unlock()
			return nil, err
		}
		f := os.NewFile(uintptr(fd), path)
		files = append(files, f)
		if syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			unlock()
			return nil, errors.New("下载引擎仍在运行，拒绝删除应用数据")
		}
	}
	return unlock, nil
}

