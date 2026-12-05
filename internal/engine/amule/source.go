package amule

import (
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

type FileLink struct {
	Name, Hash string
	Size       int64
}

// Only file links are downloads. Server/serverlist links must never execute here.
func ParseLink(s string) (FileLink, error) {
	bad := errors.New("请输入有效的 ED2K 文件链接（文件名、大小及 32 位文件哈希）")
	p := strings.Split(strings.TrimSpace(s), "|")
	if len(p) < 6 || !strings.EqualFold(p[0], "ed2k://") || p[1] != "file" || p[len(p)-1] != "/" {
		return FileLink{}, bad
	}
	name, err := url.PathUnescape(p[2])
	if err != nil || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") {
		return FileLink{}, bad
	}
	size, err := strconv.ParseInt(p[3], 10, 64)
	if err != nil || size <= 0 {
		return FileLink{}, bad
	}
	h, err := hex.DecodeString(p[4])
	if err != nil || len(h) != 16 {
		return FileLink{}, bad
	}
	// Retain only the verified file identity; optional source URLs are not fetched.
	return FileLink{Name: name, Hash: strings.ToLower(p[4]), Size: size}, nil
}
func (f FileLink) Link() string {
	return "ed2k://|file|" + url.PathEscape(f.Name) + "|" + strconv.FormatInt(f.Size, 10) + "|" + f.Hash + "|/"
}

