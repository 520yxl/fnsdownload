//go:build !linux

package app

import "os"

func uninstallMounts() (map[string]bool, error) { return map[string]bool{}, nil }

func uninstallDevice(info os.FileInfo) uint64          { return 0 }
func lockUninstallEngines(root string) (func(), error) { return func() {}, nil }

