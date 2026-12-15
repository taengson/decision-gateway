package desktop

import (
	"bytes"
	"crypto/sha256"
	gatewayconfig "decision-gateway/internal/config"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

var ErrInvalid = errors.New("invalid configuration")

// Config preserves the complete set of fields supported by the CLI.
type Config struct {
	LANHTTP    bool                      `json:"lan_http,omitempty"`
	Listen     string                    `json:"listen,omitempty"`
	Mappings   []Mapping                 `json:"mappings"`
	ModelPools []gatewayconfig.ModelPool `json:"model_pools,omitempty"`
	Private    *Private                  `json:"private,omitempty"`
	Decision   *Decision                 `json:"decision,omitempty"`
}
type Decision struct {
	Enabled        bool   `json:"enabled"`
	Model          string `json:"model"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}
type Mapping struct {
	ModelAliases   []gatewayconfig.ModelAlias `json:"model_aliases,omitempty"`
	Name           string                     `json:"name,omitempty"`
	RewriteOrigin  bool                       `json:"rewrite_origin,omitempty"`
	HTTPS          *ServiceTLS                `json:"https,omitempty"`
	LANWebPort     int                        `json:"lan_web_port,omitempty"`
	PublicHost     string                     `json:"public_host,omitempty"`
	EntryPath      string                     `json:"entry_path,omitempty"`
	Prefix         string                     `json:"prefix"`
	TargetURL      string                     `json:"target_url"`
	Criteria       string                     `json:"criteria,omitempty"`
	WebRoot        bool                       `json:"web_root,omitempty"`
	Active         *bool                      `json:"active,omitempty"`
	Type           string                     `json:"type,omitempty"`
	APIKeyFile     string                     `json:"api_key_file,omitempty"`
	APIKeyRef      string                     `json:"api_key_ref,omitempty"`
	APIKeyVaultRef string                     `json:"api_key_vault_ref,omitempty"`
}
type ServiceTLS = gatewayconfig.ServiceTLS

type Private struct {
	LegacyHTTP      bool     `json:"http,omitempty"`
	AccessPolicyRef string   `json:"access_policy_ref,omitempty"`
	PublicOrigin    string   `json:"public_origin"`
	CertFile        string   `json:"cert_file"`
	KeyFile         string   `json:"key_file"`
	ClientCIDRs     []string `json:"client_cidrs"`
}

func NewConfig() Config { return Config{Listen: "127.0.0.1:4040", Mappings: []Mapping{}} }

// Import converts relative references without touching the source or referenced files.
// tlsDir must be explicitly supplied and absolute if either TLS path is relative.
func Import(source, tlsDir string) (Config, error) {
	var c Config
	if !filepath.IsAbs(source) {
		return c, ErrInvalid
	}
	b, err := os.ReadFile(source)
	if err != nil {
		return c, errors.New("cannot read configuration")
	}
	if err = uniqueJSON(b); err != nil {
		return c, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return Config{}, ErrInvalid
	}
	for i := range c.Mappings {
		if h := c.Mappings[i].HTTPS; h != nil {
			for _, path := range []*string{&h.CertFile, &h.KeyFile, &h.CAFile} {
				if *path != "" && !filepath.IsAbs(*path) {
					if !filepath.IsAbs(tlsDir) {
						return Config{}, errors.New("absolute TLS base directory confirmation required")
					}
					*path = filepath.Join(tlsDir, *path)
				}
			}
		}
		p := c.Mappings[i].APIKeyFile
		if p != "" && !filepath.IsAbs(p) {
			c.Mappings[i].APIKeyFile = filepath.Join(filepath.Dir(source), p)
		}
	}
	if c.Private != nil {
		for _, p := range []*string{&c.Private.CertFile, &c.Private.KeyFile} {
			if *p != "" && !filepath.IsAbs(*p) {
				if !filepath.IsAbs(tlsDir) {
					return Config{}, errors.New("absolute TLS base directory confirmation required")
				}
				*p = filepath.Join(tlsDir, *p)
			}
		}
	}
	return c, nil
}

func uniqueJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var value func() error
	value = func() error {
		t, e := d.Token()
		if e != nil {
			return e
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return e
				}
				s, ok := k.(string)
				if !ok || seen[s] {
					return ErrInvalid
				}
				seen[s] = true
				if e = value(); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		case '[':
			for d.More() {
				if e := value(); e != nil {
					return e
				}
			}
			_, e = d.Token()
			return e
		default:
			return ErrInvalid
		}
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrInvalid
	}
	return nil
}

func encode(c Config) ([]byte, error) {
	for _, m := range c.Mappings {
		if m.HTTPS != nil && (!filepath.IsAbs(m.HTTPS.CertFile) || !filepath.IsAbs(m.HTTPS.KeyFile) || (m.HTTPS.CAFile != "" && !filepath.IsAbs(m.HTTPS.CAFile))) {
			return nil, ErrInvalid
		}
		if m.APIKeyFile != "" && !filepath.IsAbs(m.APIKeyFile) {
			return nil, ErrInvalid
		}
	}
	if c.Private != nil {
		for _, p := range []string{c.Private.CertFile, c.Private.KeyFile} {
			if p != "" && !filepath.IsAbs(p) {
				return nil, ErrInvalid
			}
		}
	}
	return json.MarshalIndent(c, "", "  ")
}

// fingerprints never leave the management layer.
func fingerprints(c Config) (map[string]string, error) { return fingerprintsWithReader(c, nil) }

const deferredVaultFingerprint = "deferred-until-start"

func fingerprintsForSave(c Config) (map[string]string, error) {
	return fingerprintConfig(c, nil, false)
}
func fingerprintsWithReader(c Config, read func(string) (string, error)) (map[string]string, error) {
	return fingerprintConfig(c, read, true)
}
func fingerprintConfig(c Config, read func(string) (string, error), resolve bool) (map[string]string, error) {
	paths := []string{}
	for _, m := range c.Mappings {
		if m.HTTPS != nil {
			paths = append(paths, m.HTTPS.CertFile, m.HTTPS.KeyFile)
		}
		if m.APIKeyFile != "" {
			paths = append(paths, m.APIKeyFile)
		}
	}
	if c.Private != nil {
		paths = append(paths, c.Private.CertFile, c.Private.KeyFile)
	}
	out := map[string]string{}
	for _, m := range c.Mappings {
		if m.APIKeyRef != "" {
			return nil, errors.New("기존 Keychain 참조가 있습니다. API 키를 새로 입력하세요")
		}
		if m.APIKeyVaultRef != "" {
			if !resolve {
				out["vault:"+m.APIKeyVaultRef] = deferredVaultFingerprint
				continue
			}
			if read == nil {
				return nil, errors.New("보관함을 잠금 해제하세요")
			}
			key, err := read(m.APIKeyVaultRef)
			if err != nil {
				return nil, err
			}
			h := sha256.Sum256([]byte(key))
			out["vault:"+m.APIKeyVaultRef] = hex.EncodeToString(h[:])
		}
	}
	for _, p := range paths {
		if p == "" || !filepath.IsAbs(p) {
			return nil, ErrInvalid
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return nil, errors.New("referenced file unavailable")
		}
		h := sha256.Sum256(b)
		out[p] = hex.EncodeToString(h[:])
	}
	return out, nil
}
