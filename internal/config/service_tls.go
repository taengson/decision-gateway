package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"time"
)

// ServiceTLS encrypts only a mapping's dedicated service port.
type ServiceTLS struct {
	CertFile    string           `json:"cert_file"`
	KeyFile     string           `json:"key_file"`
	CAFile      string           `json:"ca_file,omitempty"`
	Certificate *tls.Certificate `json:"-"`
}

func (s *ServiceTLS) Validate(host string) error {
	cert, err := tls.LoadX509KeyPair(s.CertFile, s.KeyFile)
	if err != nil || len(cert.Certificate) == 0 {
		return errors.New("HTTPS 인증서와 개인키를 읽을 수 없거나 서로 일치하지 않습니다")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return errors.New("HTTPS 인증서가 유효하지 않거나 만료되었습니다")
	}
	if leaf.IsCA {
		return errors.New("인증기관 인증서 대신 서버 인증서를 지정하세요")
	}
	for _, raw := range cert.Certificate[1:] {
		issuer, err := x509.ParseCertificate(raw)
		if err != nil || time.Now().Before(issuer.NotBefore) || !time.Now().Before(issuer.NotAfter) {
			return errors.New("HTTPS 인증서 체인이 유효하지 않거나 만료되었습니다")
		}
	}
	if len(leaf.ExtKeyUsage) > 0 {
		server := false
		for _, usage := range leaf.ExtKeyUsage {
			if usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny {
				server = true
			}
		}
		if !server {
			return errors.New("HTTPS 서버 용도의 인증서가 아닙니다")
		}
	}
	if leaf.VerifyHostname(host) != nil {
		return errors.New("HTTPS 인증서가 Gateway 수신 IP 주소와 일치하지 않습니다")
	}
	s.Certificate = &cert
	return nil
}
