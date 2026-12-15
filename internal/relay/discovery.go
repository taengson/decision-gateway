package relay

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"decision-gateway/internal/config"
	"decision-gateway/internal/decision"
	"decision-gateway/internal/routing"
)

const discoveryPath = "/__gateway/find"

var decisionEndpoint = "http://127.0.0.1:8899/v1/systemone"
var discoveryPage = template.Must(template.New("discovery").Parse(`<!doctype html><html lang="ko"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>서비스 찾기 · Decision Gateway</title><style>body{font:15px -apple-system,BlinkMacSystemFont,sans-serif;background:#f5f7f6;color:#263b31;margin:0;padding:12vh 20px}main{max-width:560px;margin:auto;background:white;border:1px solid #e0e9e2;border-radius:14px;padding:28px}h1{font-size:21px}p{line-height:1.6;color:#596d62}label{display:block;font-weight:700;margin-top:20px}input{box-sizing:border-box;width:100%;padding:12px;border:1px solid #c9d7ce;border-radius:7px;margin:8px 0 12px;font:inherit}button{background:#305d4c;color:white;border:0;border-radius:7px;padding:11px 18px;cursor:pointer}code{overflow-wrap:anywhere}</style></head><body><main><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Result}}<p>서비스 공개 주소: <code>{{.Result}}</code></p>{{end}}<form action="/__gateway/find" method="get"><label for="path">접속할 경로</label><input id="path" name="path" value="{{.Path}}" placeholder="예: /ai채팅" required maxlength="2048"><button type="submit">주소 확인</button><p id="waiting" role="status" hidden>서비스를 찾고 있습니다. 잠시 기다려 주세요.</p></form><script>document.querySelector("form").addEventListener("submit",function(){document.getElementById("waiting").hidden=false;this.querySelector("button").disabled=true})</script></main></body></html>`))

type discoveryData struct{ Title, Message, Path, Result string }

func browserNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet || r.ContentLength != 0 || r.Header.Get("Upgrade") != "" {
		return false
	}
	dest := r.Header.Get("Sec-Fetch-Dest")
	if dest != "" && dest != "document" {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

// directBrowserNavigation accepts document navigations without a referrer when
// fetch metadata is absent, as in browsers that do not send all those headers.
// A same-origin web app navigation with a referrer retains the root fallback.
func directBrowserNavigation(r *http.Request) bool {
	if r.URL.Path == "/" || !browserNavigation(r) || r.Referer() != "" {
		return false
	}
	mode := r.Header.Get("Sec-Fetch-Mode")
	site := r.Header.Get("Sec-Fetch-Site")
	user := r.Header.Get("Sec-Fetch-User")
	return (mode == "" || mode == "navigate") && (site == "" || site == "none") && (user == "" || user == "?1")
}
func (g *Gateway) serveDiscovery(w http.ResponseWriter, r *http.Request, explicit bool) int {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; form-action 'self'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	render := func(status int, data discoveryData) int {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_ = discoveryPage.Execute(w, data)
		return status
	}
	if !browserNavigation(r) {
		http.Error(w, "not found", http.StatusNotFound)
		return http.StatusNotFound
	}
	path := r.URL.Path
	if explicit {
		if r.URL.RawQuery == "" {
			return render(http.StatusOK, discoveryData{Title: "서비스 찾기", Message: "접속할 서비스의 경로 또는 키워드를 입력하세요."})
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["path"]) != 1 {
			return render(http.StatusBadRequest, discoveryData{Title: "주소를 확인해 주세요", Message: "경로를 입력해 다시 시도하세요."})
		}
		path = query.Get("path")
	}
	if len(path) > 2048 || path == "" || strings.ContainsAny(path, "?#") || config.ValidatePath((&url.URL{Path: path}).EscapedPath()) != nil || strings.HasPrefix(path, "/__gateway") {
		return render(http.StatusBadRequest, discoveryData{Title: "주소를 확인해 주세요", Message: "Gateway 경로를 /로 시작해 입력하세요.", Path: path})
	}
	if id := routing.Match(path, g.mappings); id != "" {
		for _, m := range g.mappings {
			if m.ID == id && (m.Active == nil || *m.Active) {
				http.Redirect(w, r, (&url.URL{Path: path}).String(), http.StatusSeeOther)
				return http.StatusSeeOther
			}
		}
		return render(http.StatusNotFound, discoveryData{Title: "사용할 수 없는 서비스입니다", Message: "다른 경로를 입력해 주세요.", Path: path})
	}
	select {
	case g.decisionSlots <- struct{}{}:
		defer func() { <-g.decisionSlots }()
	default:
		return render(http.StatusServiceUnavailable, discoveryData{Title: "서비스 찾기가 사용 중입니다", Message: "잠시 후 다시 시도하거나 등록된 경로를 입력해 주세요.", Path: path})
	}
	seconds := g.decision.TimeoutSeconds
	if seconds <= 0 {
		seconds = 20
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(seconds)*time.Second)
	defer cancel()
	id, err := decision.Select(ctx, decisionEndpoint, g.decision.Model, path, g.mappings)
	if errors.Is(err, decision.ErrNoMatch) {
		return render(http.StatusNotFound, discoveryData{Title: "접속할 서비스를 찾지 못했습니다", Message: "주소를 확인하고 다시 입력해 주세요.", Path: path})
	}
	if err != nil {
		return render(http.StatusServiceUnavailable, discoveryData{Title: "서비스 찾기를 사용할 수 없습니다", Message: "의사결정 모델의 실행 상태를 확인하거나 등록된 경로를 직접 입력해 주세요.", Path: path})
	}
	for _, m := range g.mappings {
		if m.ID == id && (m.Active == nil || *m.Active) {
			if m.Type == "api" {
				return render(http.StatusOK, discoveryData{Title: "로컬 LLM 서비스를 찾았습니다", Message: "API 클라이언트에 아래 Gateway 경로를 사용하세요.", Path: path, Result: m.Prefix})
			}
			http.Redirect(w, r, (&url.URL{Path: m.Prefix}).String(), http.StatusSeeOther)
			return http.StatusSeeOther
		}
	}
	return render(http.StatusServiceUnavailable, discoveryData{Title: "서비스 찾기를 사용할 수 없습니다", Message: "선택된 서비스를 확인할 수 없습니다. 다시 시도해 주세요.", Path: path})
}
