package haproxy

import (
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
)

// These public CA certificates supplement incomplete server chains. They do
// not become usable unless each chains to the machine's existing CA bundle.
//
//go:embed intermediates.pem
var supplementalPEM []byte

// WriteCABundle adds only verified CA certificates to the existing CA bundle.
// The caller owns dir and removes the resulting file after HAProxy exits.
func WriteCABundle(dir string) (string, error) {
	system := systemCAFile()
	if system == "" {
		return "", errors.New("시스템 CA 인증서 파일을 찾을 수 없습니다")
	}
	base, err := os.ReadFile(system)
	if err != nil {
		return "", errors.New("시스템 CA 인증서를 읽을 수 없습니다")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(base) {
		return "", errors.New("시스템 CA 인증서가 올바르지 않습니다")
	}
	intermediates := x509.NewCertPool()
	var certs []*x509.Certificate
	rest := supplementalPEM
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return "", errors.New("추가 인증서 형식 오류")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return "", errors.New("추가 CA 인증서가 올바르지 않습니다")
		}
		certs = append(certs, cert)
		intermediates.AddCert(cert)
	}
	if len(certs) == 0 {
		return "", errors.New("추가 CA 인증서가 없습니다")
	}
	for _, cert := range certs {
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}); err != nil {
			return "", errors.New("추가 CA 인증서를 시스템 신뢰 루트로 검증하지 못했습니다")
		}
	}
	path := filepath.Join(dir, "ca-bundle.pem")
	bundle := append(append(base, '\n'), supplementalPEM...)
	if err := os.WriteFile(path, bundle, 0600); err != nil {
		return "", errors.New("CA 인증서 파일을 만들 수 없습니다")
	}
	return path, nil
}
