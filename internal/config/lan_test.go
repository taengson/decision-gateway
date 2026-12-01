package config_test

import (
	"decision-gateway/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestLANHTTPPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		json  string
		valid bool
	}{
		{`{"listen":"192.168.1.10:4040","lan_http":true,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1"}]}`, true},
		{`{"listen":"192.168.1.10:4040","mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1"}]}`, false},
		{`{"listen":"203.0.113.1:4040","lan_http":true,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1"}]}`, false},
		{`{"listen":"0.0.0.0:4040","lan_http":true,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1"}]}`, false},
		{`{"listen":"192.168.1.10:4040","lan_http":true,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1","lan_web_port":4041}]}`, true},
		{`{"listen":"127.0.0.1:4040","mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1","lan_web_port":4041}]}`, false},
		{`{"listen":"192.168.1.10:4040","lan_http":true,"mappings":[{"prefix":"/web","target_url":"http://127.0.0.1:1","lan_web_port":4040}]}`, false},
		{`{"listen":"192.168.1.10:4040","lan_http":true,"mappings":[{"prefix":"/one","target_url":"http://127.0.0.1:1","lan_web_port":4041},{"prefix":"/two","target_url":"http://127.0.0.1:2","lan_web_port":4041}]}`, false},
		{`{"listen":"192.168.1.10:4040","lan_http":true,"mappings":[{"prefix":"/api","type":"api","target_url":"http://127.0.0.1:1","lan_web_port":4041}]}`, false},
	} {
		if err := os.WriteFile(path, []byte(tc.json), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := config.Load(path)
		if (err == nil) != tc.valid {
			t.Fatalf("valid=%v err=%v config=%s", tc.valid, err, tc.json)
		}
	}
}
