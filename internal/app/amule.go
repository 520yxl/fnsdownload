package app

import (
	"encoding/json"
	amuleengine "github.com/520yxl/fnsdownload/internal/engine/amule"
	"net/http"
)

func (h *Handler) amuleRoutes() {
	h.mux.HandleFunc("GET /api/amule/settings", func(w http.ResponseWriter, r *http.Request) {
		if !requireGatewayUser(w, r) {
			return
		}
		if h.amuleEngine == nil {
			writeError(w, 503, "尚未打包 ED2K 引擎")
			return
		}
		writeJSON(w, 200, map[string]any{"options": h.amuleEngine.Options()})
	})
	h.mux.HandleFunc("PUT /api/amule/settings", func(w http.ResponseWriter, r *http.Request) {
		if !requireGatewayUser(w, r) {
			return
		}
		if h.amuleEngine == nil {
			writeError(w, 503, "尚未打包 ED2K 引擎")
			return
		}
		var o amuleengine.Options
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&o) != nil {
			writeError(w, 400, "无效的 ED2K 设置")
			return
		}
		if err := h.amuleEngine.Configure(r.Context(), o); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, o)
	})
	h.mux.HandleFunc("GET /api/amule/network", func(w http.ResponseWriter, r *http.Request) {
		if !requireGatewayUser(w, r) {
			return
		}
		if h.amuleEngine == nil {
			writeError(w, 503, "尚未打包 ED2K 引擎")
			return
		}
		v, err := h.amuleEngine.Network(r.Context())
		if err != nil {
			writeError(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, v)
	})
	for _, kind := range []string{"server", "kad"} {
		kad := kind == "kad"
		h.mux.HandleFunc("POST /api/amule/"+kind, func(w http.ResponseWriter, r *http.Request) {
			if !requireGatewayUser(w, r) {
				return
			}
			if h.amuleEngine == nil {
				writeError(w, 503, "尚未打包 ED2K 引擎")
				return
			}
			var entry amuleengine.NetworkEntry
			d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			d.DisallowUnknownFields()
			if d.Decode(&entry) != nil {
				writeError(w, 400, "无效的节点参数")
				return
			}
			if err := entry.Validate(kad); err != nil {
				writeError(w, 400, err.Error())
				return
			}
			if err := h.amuleEngine.AddNetworkEntry(r.Context(), entry, kad); err != nil {
				writeError(w, 502, err.Error())
				return
			}
			writeJSON(w, 202, map[string]string{"message": "请求已接受，请查看网络状态确认连接情况"})
		})
	}

	h.mux.HandleFunc("POST /api/amule/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		if !requireGatewayUser(w, r) {
			return
		}
		if h.amuleEngine == nil {
			writeError(w, 503, "尚未打包 ED2K 引擎")
			return
		}
		if err := h.amuleEngine.Bootstrap(r.Context()); err != nil {
			writeError(w, 502, err.Error())
			return
		}
		writeJSON(w, 202, map[string]string{"message": "已请求更新服务器和 Kad 节点；是否成功请检查网络状态"})
	})
}

