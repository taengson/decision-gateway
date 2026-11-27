package desktop

import gatewayconfig "decision-gateway/internal/config"

type MappingIssue struct {
	Index   int    `json:"index"`
	Prefix  string `json:"prefix"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// MappingIssues uses the same URL policy as the CLI, without network or keys.
func MappingIssues(c Config) []MappingIssue {
	issues := []MappingIssue{}
	seenHosts := map[string]bool{}
	for i, m := range c.Mappings {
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
