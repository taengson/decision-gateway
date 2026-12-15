package config

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"decision-gateway/internal/apikey"
	"decision-gateway/internal/keychain"
)

type Mapping struct {
	ModelAliases   []ModelAlias `json:"model_aliases,omitempty"`
	Name           string       `json:"name,omitempty"`
	RewriteOrigin  bool         `json:"rewrite_origin,omitempty"`
	HTTPS          *ServiceTLS  `json:"https,omitempty"`
	LANWebPort     int          `json:"lan_web_port,omitempty"`
	PublicHost     string       `json:"public_host,omitempty"`
	EntryPath      string       `json:"entry_path,omitempty"`
	Prefix         string       `json:"prefix"`
	TargetURL      string       `json:"target_url"`
	Criteria       string       `json:"criteria,omitempty"`
	WebRoot        bool         `json:"web_root,omitempty"`
	Active         *bool        `json:"active,omitempty"`
	Type           string       `json:"type,omitempty"`
	APIKeyFile     string       `json:"api_key_file,omitempty"`
	APIKeyRef      string       `json:"api_key_ref,omitempty"`
	APIKeyVaultRef string       `json:"api_key_vault_ref,omitempty"`
	APIKey         string       `json:"-"`
	ID             string       `json:"-"`
	Target         *url.URL     `json:"-"`
}

type ModelAlias struct {
	Alias string `json:"alias"`
	Model string `json:"model"`
}

func ValidateModelAliases(aliases []ModelAlias, kind string) error {
	if len(aliases) > 100 || (len(aliases) > 0 && kind != "api") {
		return errors.New("invalid model aliases")
	}
	seen := map[string]bool{}
	for _, a := range aliases {
		if len(a.Alias) == 0 || len(a.Alias) > 128 || len(a.Model) == 0 || len(a.Model) > 128 || strings.TrimSpace(a.Alias) != a.Alias || strings.TrimSpace(a.Model) != a.Model || strings.ContainsAny(a.Alias+a.Model, "\r\n\t") || seen[a.Alias] {
			return errors.New("invalid or duplicate model alias")
		}
		seen[a.Alias] = true
	}
	return nil
}

type Config struct {
	LANHTTP    bool        `json:"lan_http,omitempty"`
	Listen     string      `json:"listen,omitempty"`
	Mappings   []Mapping   `json:"mappings"`
	ModelPools []ModelPool `json:"model_pools,omitempty"`
	Private    *Private    `json:"private,omitempty"`
	Decision   *Decision   `json:"decision,omitempty"`
}

const DefaultDecisionModel = "vllm-sr/Vela-2.0-0.8B"

func SupportedDecisionModel(model string) bool {
	return model == DefaultDecisionModel || model == "vllm-sr/Decision-2.0-Kai-0.6B"
}

// Decision enables local, browser-only service discovery.
type Decision struct {
	Enabled        bool   `json:"enabled"`
	Model          string `json:"model"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// Private enables a directly exposed HTTPS listener restricted to trusted clients.
type Private struct {
	PublicOrigin string           `json:"public_origin"`
	CertFile     string           `json:"cert_file"`
	KeyFile      string           `json:"key_file"`
	ClientCIDRs  []string         `json:"client_cidrs"`
	Host         string           `json:"-"`
	Networks     []*net.IPNet     `json:"-"`
	Certificate  *tls.Certificate `json:"-"`
}

// Load validates the complete configuration before returning a snapshot.
func Load(path string) (*Config, error) { return LoadWithSecrets(path, nil) }

// LoadWithSecrets resolves vault references supplied privately by the desktop parent.
func LoadWithSecrets(path string, secrets map[string]string) (*Config, error) {
	return load(path, secrets, true)
}

// LoadStructure validates references and policy without resolving API key values.
// It is for editing only: the returned configuration must never be served.
func LoadStructure(path string) (*Config, error) { return load(path, nil, false) }
func load(path string, secrets map[string]string, resolve bool) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err = rejectDuplicates(b); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var c Config
	if err = dec.Decode(&c); err != nil {
		return nil, err
	}
	if err = dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("configuration must contain exactly one JSON value")
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:4040"
	}
	host, port, err := net.SplitHostPort(c.Listen)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || ip.IsUnspecified() || ip.IsMulticast() || (c.Private == nil && !ip.IsLoopback() && !(c.LANHTTP && ip.IsPrivate())) {
		return nil, errors.New("invalid or unauthorized listen address")
	}
	if c.LANHTTP && (c.Private != nil || (!ip.IsPrivate() && !ip.IsLoopback())) {
		return nil, errors.New("invalid LAN HTTP configuration")
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return nil, errors.New("invalid listen port")
	}
	if c.Private != nil {
		if err := c.Private.validate(); err != nil {
			return nil, err
		}
	}
	if c.Decision != nil && c.Decision.Enabled {
		if c.Decision.Model == "" {
			c.Decision.Model = DefaultDecisionModel
		}
		if !SupportedDecisionModel(c.Decision.Model) {
			return nil, errors.New("invalid decision model")
		}
		if c.Decision.TimeoutSeconds == 0 {
			c.Decision.TimeoutSeconds = 20
		}
		if c.Decision.TimeoutSeconds < 1 || c.Decision.TimeoutSeconds > 120 {
			return nil, errors.New("invalid decision timeout")
		}
	}
	if len(c.Mappings) == 0 {
		return nil, errors.New("at least one mapping is required")
	}
	for i := range c.Mappings {
		m := &c.Mappings[i]
		if err := ValidatePath(m.Prefix); err != nil || m.Prefix == "/" || strings.HasSuffix(m.Prefix, "/") || strings.ContainsAny(m.Prefix, "%?#") {
			return nil, fmt.Errorf("invalid prefix %q", m.Prefix)
		}
		if c.Decision != nil && c.Decision.Enabled && (m.Prefix == "/__gateway" || strings.HasPrefix(m.Prefix, "/__gateway/")) {
			return nil, errors.New("reserved decision path")
		}
		if m.Type == "" {
			m.Type = "web"
		}
		if m.Type != "web" && m.Type != "api" {
			return nil, errors.New("invalid mapping type")
		}
		if err := ValidateModelAliases(m.ModelAliases, m.Type); err != nil {
			return nil, err
		}
		if m.RewriteOrigin && m.Type != "web" {
			return nil, errors.New("origin rewriting requires a web mapping")
		}
		if m.LANWebPort != 0 {
			if !c.LANHTTP || c.Private != nil || m.Type != "web" || m.LANWebPort < 1 || m.LANWebPort > 65535 || m.LANWebPort == p {
				return nil, errors.New("invalid LAN web port")
			}
			for j := 0; j < i; j++ {
				if c.Mappings[j].LANWebPort == m.LANWebPort {
					return nil, errors.New("duplicate LAN web port")
				}
			}
		}
		if m.HTTPS != nil {
			if m.LANWebPort == 0 || m.Type != "web" || c.Private != nil {
				return nil, errors.New("service HTTPS requires a dedicated LAN web port")
			}
			if err := m.HTTPS.Validate(host); err != nil {
				return nil, err
			}
		}
		if err := ValidateWebHost(m.PublicHost, m.Type); err != nil {
			return nil, err
		}
		if m.PublicHost != "" {
			m.PublicHost = CanonicalHost(m.PublicHost)
			for j := 0; j < i; j++ {
				if CanonicalHost(c.Mappings[j].PublicHost) == m.PublicHost {
					return nil, errors.New("duplicate web public host")
				}
			}
			if c.Private != nil {
				if RequestHostname(c.Private.Host) == m.PublicHost {
					return nil, errors.New("web public host conflicts with gateway host")
				}
				cert, err := x509.ParseCertificate(c.Private.Certificate.Certificate[0])
				if err != nil || cert.VerifyHostname(m.PublicHost) != nil {
					return nil, errors.New("web public host is not covered by gateway certificate")
				}
			}
		}
		if err := ValidateEntryPath(m.EntryPath, m.Type); err != nil {
			return nil, err
		}
		if m.WebRoot && m.Type != "web" {
			return nil, errors.New("root mapping must be a web service")
		}
		for j := 0; j < i; j++ {
			if m.WebRoot && c.Mappings[j].WebRoot {
				return nil, errors.New("only one root web service is allowed")
			}
			p := c.Mappings[j].Prefix
			if p == m.Prefix || strings.HasPrefix(p, m.Prefix+"/") || strings.HasPrefix(m.Prefix, p+"/") {
				return nil, errors.New("overlapping prefixes")
			}
		}
		u, err := ValidateTargetURL(m.TargetURL, c.Private != nil)
		if err != nil {
			return nil, err
		}
		ip := net.ParseIP(u.Hostname())
		sources := 0
		for _, source := range []string{m.APIKeyFile, m.APIKeyRef, m.APIKeyVaultRef} {
			if source != "" {
				sources++
			}
		}
		if sources > 1 {
			return nil, errors.New("multiple API key sources")
		}
		if m.APIKeyVaultRef != "" {
			ref := m.APIKeyVaultRef
			_, refErr := hex.DecodeString(ref)
			if len(ref) != 32 || refErr != nil || m.Type != "api" || (u.Scheme != "https" && !ip.IsPrivate()) {
				return nil, errors.New("invalid vault API key")
			}
			if resolve {
				key, ok := secrets[ref]
				normalized, keyErr := apikey.Normalize(key)
				if !ok || keyErr != nil || normalized != key {
					return nil, errors.New("invalid vault API key")
				}
				m.APIKey = key
			}
		}

		if m.APIKeyRef != "" {
			if m.Type != "api" || (u.Scheme != "https" && !ip.IsPrivate()) || len(m.APIKeyRef) != 32 {
				return nil, errors.New("invalid Keychain API key reference")
			}
			if _, err := hex.DecodeString(m.APIKeyRef); err != nil {
				return nil, errors.New("invalid Keychain API key reference")
			}
			if resolve {
				key, err := keychain.Read(m.APIKeyRef)
				if normalized, validationErr := apikey.Normalize(key); err != nil || validationErr != nil || normalized != key {
					return nil, errors.New("invalid Keychain API key")
				}
				m.APIKey = key
			}
		}
		if m.APIKeyFile != "" {
			if m.Type != "api" || (u.Scheme != "https" && !ip.IsPrivate()) {
				return nil, errors.New("API key requires an HTTPS API mapping")
			}
			keyPath := m.APIKeyFile
			if !filepath.IsAbs(keyPath) {
				keyPath = filepath.Join(filepath.Dir(path), keyPath)
			}
			if resolve {
				key, err := readAPIKey(keyPath)
				if err != nil {
					return nil, errors.New("invalid API key file")
				}
				m.APIKey = key
			}
		}
		m.Target = u
		sum := sha256.Sum256([]byte(m.Prefix))
		m.ID = hex.EncodeToString(sum[:])
	}
	if err := ValidateModelPools(c.ModelPools, c.Mappings); err != nil {
		return nil, err
	}
	return &c, nil
}

func readAPIKey(path string) (string, error) {
	// Windows ACL validation is not implemented. Do not accept a key file until
	// its effective access can be checked; desktop vault references still work.
	if runtime.GOOS == "windows" {
		return "", errors.New("key file permissions unavailable")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("invalid key")
	}
	if info.Mode().Perm()&0077 != 0 {
		return "", errors.New("invalid key")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() {
		return "", errors.New("invalid key")
	}
	if actual.Mode().Perm()&0077 != 0 {
		return "", errors.New("invalid key")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) == 0 || len(b) > 4096 {
		return "", errors.New("invalid key")
	}
	// A single final newline is convenient for secret files.
	s := strings.TrimSuffix(string(b), "\n")
	if normalized, err := apikey.Normalize(s); err != nil || normalized != s {
		return "", errors.New("invalid key")
	}
	return s, nil
}

func (p *Private) validate() error {
	u, err := url.Parse(p.PublicOrigin)
	if err != nil || u == nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("invalid private public origin")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return errors.New("invalid public port")
	}
	if len(p.ClientCIDRs) == 0 {
		return errors.New("client CIDRs required")
	}
	for _, s := range p.ClientCIDRs {
		_, network, err := net.ParseCIDR(s)
		if err != nil {
			return errors.New("invalid client CIDR")
		}
		p.Networks = append(p.Networks, network)
	}
	cert, err := tls.LoadX509KeyPair(p.CertFile, p.KeyFile)
	if err != nil || len(cert.Certificate) == 0 {
		return errors.New("invalid TLS certificate or key")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) || leaf.VerifyHostname(u.Hostname()) != nil {
		return errors.New("TLS certificate does not match public origin or is expired")
	}
	p.Host = u.Host
	p.Certificate = &cert
	return nil
}

// ValidatePath rejects paths whose interpretation can vary across proxies.
func ValidatePath(raw string) error {
	if raw == "" || raw[0] != '/' || strings.Contains(raw, "//") || strings.Contains(raw, "\\") {
		return errors.New("invalid path")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' {
			if i+2 >= len(raw) {
				return errors.New("invalid escape")
			}
			v, err := strconv.ParseUint(raw[i+1:i+3], 16, 8)
			if err != nil || v == '/' || v == '\\' || v == '%' {
				return errors.New("ambiguous escape")
			}
			i += 2
		}
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return err
	}
	for _, c := range decoded {
		if c < 0x20 || c == 0x7f {
			return errors.New("control character in path")
		}
	}
	for _, part := range strings.Split(decoded, "/") {
		if part == "." || part == ".." {
			return errors.New("dot segment")
		}
	}
	return nil
}

func rejectDuplicates(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var value func() error
	value = func() error {
		t, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return err
				}
				s, ok := k.(string)
				if !ok || seen[s] {
					return errors.New("duplicate or invalid JSON key")
				}
				seen[s] = true
				if err := value(); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case '[':
			for d.More() {
				if err := value(); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		default:
			return errors.New("invalid JSON")
		}
	}
	return value()
}
