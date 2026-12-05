package amule

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"unicode"
)

// NetworkEntry describes a server or a single Kad bootstrap contact.
type NetworkEntry struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Name string `json:"name,omitempty"`
}

func (n NetworkEntry) Validate(kad bool) error {
	if n.Port < 1 || n.Port > 65535 {
		return errors.New("端口必须在 1–65535 之间")
	}
	ip := net.ParseIP(n.Host)
	if kad {
		if ip == nil || ip.To4() == nil {
			return errors.New("Kad 引导节点必须使用 IPv4 地址")
		}
	} else if ip == nil {
		if len(n.Host) == 0 || len(n.Host) > 253 {
			return errors.New("请输入服务器 IPv4 地址或域名")
		}
		for _, label := range strings.Split(n.Host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return errors.New("服务器域名无效")
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
					return errors.New("服务器域名无效")
				}
			}
		}
	} else if ip.To4() == nil {
		return errors.New("服务器请使用 IPv4 地址或域名")
	}
	if len([]rune(n.Name)) > 128 || strings.IndexFunc(n.Name, unicode.IsControl) >= 0 {
		return errors.New("服务器名称无效或超过 128 个字符")
	}
	return nil
}

// AddNetworkEntry submits to the private aMule instance. Acceptance does not
// imply that a server or Kad contact is reachable.
func (e *Engine) AddNetworkEntry(ctx context.Context, n NetworkEntry, kad bool) error {
	n.Host = strings.TrimSpace(n.Host)
	n.Name = strings.TrimSpace(n.Name)
	if err := n.Validate(kad); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ready(ctx); err != nil {
		return err
	}
	if kad {
		return e.request(ctx, "POST", "kad/bootstrap", map[string]any{"ip": n.Host, "port": n.Port}, nil)
	}
	return e.request(ctx, "POST", "servers", map[string]string{"address": net.JoinHostPort(n.Host, strconv.Itoa(n.Port)), "name": n.Name}, nil)
}

