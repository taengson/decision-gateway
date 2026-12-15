package desktop

import (
	"net"
	"strconv"

	gatewayconfig "decision-gateway/internal/config"
)

type MappingIssue struct {
	Index   int    `json:"index"`
	Prefix  string `json:"prefix"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// MappingIssues uses the same URL policy as the CLI, without network or keys.
func MappingIssues(c Config) []MappingIssue {
	issues := []MappingIssue{}
	mappings := make([]gatewayconfig.Mapping, len(c.Mappings))
	for i, m := range c.Mappings {
		mappings[i] = gatewayconfig.Mapping{Prefix: m.Prefix, Type: m.Type, Active: m.Active, ModelAliases: m.ModelAliases}
	}
	if err := gatewayconfig.ValidateModelPools(c.ModelPools, mappings); err != nil {
		issues = append(issues, MappingIssue{Index: 0, Field: "model_pools", Message: "공통 모델 설정을 확인하세요: " + err.Error()})
	}
	seenHosts := map[string]bool{}
	seenPorts := map[int]bool{}
	listenHost, listenPort, _ := net.SplitHostPort(c.Listen)
	basePort, _ := strconv.Atoi(listenPort)
	for i, m := range c.Mappings {
		if err := gatewayconfig.ValidateModelAliases(m.ModelAliases, m.Type); err != nil {
			issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "model_aliases", Message: "별칭과 실제 모델명을 입력하고 중복 별칭을 제거하세요."})
		}
		if m.RewriteOrigin && m.Type == "api" {
			issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "target_url", Message: "로그인 요청 출처 호환은 웹 서비스에서만 사용할 수 있습니다."})
		}
		if m.LANWebPort != 0 {
			if !c.LANHTTP || c.Private != nil || m.Type == "api" || m.LANWebPort < 1 || m.LANWebPort > 65535 || m.LANWebPort == basePort || seenPorts[m.LANWebPort] {
				issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "lan_web_port", Message: "서비스 포트는 1~65535여야 하며 수신 포트나 다른 서비스 포트와 겹치지 않아야 합니다."})
			}
			seenPorts[m.LANWebPort] = true
		}
		if m.HTTPS != nil {
			message := ""
			if m.LANWebPort == 0 || !c.LANHTTP || c.Private != nil || m.Type == "api" {
				message = "HTTPS 접속에는 웹 서비스 전용 포트가 필요합니다."
			} else {
				copy := *m.HTTPS
				if err := copy.Validate(listenHost); err != nil {
					message = err.Error()
				}
			}
			if message != "" {
				issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "lan_web_port", Message: message})
			}
		}
		if err := gatewayconfig.ValidateWebHost(m.PublicHost, m.Type); err != nil {
			issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "public_host", Message: "전용 호스트명은 포트·프로토콜 없는 웹 서비스 DNS 이름이어야 합니다. 예: jira.localhost"})
		} else if m.PublicHost != "" {
			host := gatewayconfig.CanonicalHost(m.PublicHost)
			if seenHosts[host] {
				issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "public_host", Message: "다른 서비스에서 같은 전용 호스트명을 사용 중입니다."})
			}
			seenHosts[host] = true
		}

		if err := gatewayconfig.ValidateEntryPath(m.EntryPath, m.Type); err != nil {
			issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "entry_path", Message: "시작 페이지는 웹 서비스의 /로 시작하는 경로여야 합니다. 외부 주소·쿼리·프래그먼트·상위 경로 이동은 사용할 수 없습니다."})
		}
		if _, err := gatewayconfig.ValidateTargetURL(m.TargetURL, c.Private != nil); err != nil {
			message := "대상 URL을 확인하세요. 내부 IP의 http/https 또는 https 도메인 주소를 입력하세요. 사용자 정보·쿼리·프래그먼트는 사용할 수 없습니다."
			switch {
			case m.TargetURL == "":
				message = "대상 URL을 입력하세요."
			case err.Error() == "invalid target port":
				message = "대상 URL의 포트는 1~65535여야 합니다."
			}
			issues = append(issues, MappingIssue{Index: i, Prefix: m.Prefix, Field: "target_url", Message: message})
		}
	}
	return issues
}
