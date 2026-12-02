package desktop

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// PrepareServiceHTTPS prepares files only; saving and restarting remain explicit.
// Existing managed certificates are reused only when their key, date and IP match.
func (m *Manager) PrepareServiceHTTPS(c Config, index int) (*ServiceTLS, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return nil, errors.New("manager closed")
	}
	if index < 0 || index >= len(c.Mappings) || c.Mappings[index].Type == "api" || !c.LANHTTP || c.Private != nil || c.Mappings[index].LANWebPort == 0 {
		return nil, errors.New("먼저 사설망 HTTP 접속과 웹 서비스 전용 포트를 설정하세요")
	}
	host, _, err := net.SplitHostPort(c.Listen)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return nil, errors.New("Gateway 사설 IP 주소를 확인하세요")
	}
	if current := c.Mappings[index].HTTPS; current != nil {
		copy := *current
		if err := copy.Validate(host); err != nil {
			return nil, err
		}
		return &copy, nil
	}
	// Reuse managed certificates from earlier versions when they cover this IP.
	candidates := []*ServiceTLS{}
	for _, mapping := range c.Mappings {
		if mapping.HTTPS != nil {
			candidate := *mapping.HTTPS
			candidates = append(candidates, &candidate)
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(m.dir, "tls", "gateway-*"))
	for _, dir := range dirs {
		candidate := &ServiceTLS{CertFile: filepath.Join(dir, "server.pem"), KeyFile: filepath.Join(dir, "server-key.pem")}
		ca := filepath.Join(dir, "trust-ca.crt")
		if _, err := os.Stat(ca); err == nil {
			candidate.CAFile = ca
		}
		candidates = append(candidates, candidate)
	}
	for _, candidate := range candidates {
		if candidate.Validate(host) == nil {
			return candidate, nil
		}
	}
	return generateServiceTLS(filepath.Join(m.dir, "tls"), ip)
}

func generateServiceTLS(base string, ip net.IP) (_ *ServiceTLS, err error) {
	if err = os.MkdirAll(base, 0700); err != nil {
		return nil, errors.New("인증서 저장 폴더를 만들 수 없습니다")
	}
	dir, err := os.MkdirTemp(base, "gateway-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial := func() (*big.Int, error) { return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128)) }
	caSerial, err := serial()
	if err != nil {
		return nil, err
	}
	serverSerial, err := serial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: caSerial, Subject: pkix.Name{CommonName: "Decision Gateway Local CA"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	leaf := &x509.Certificate{SerialNumber: serverSerial, Subject: pkix.Name{CommonName: ip.String()}, IPAddresses: []net.IP{ip}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	out := &ServiceTLS{CertFile: filepath.Join(dir, "server.pem"), KeyFile: filepath.Join(dir, "server-key.pem"), CAFile: filepath.Join(dir, "trust-ca.crt")}
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})...)
	for path, data := range map[string][]byte{out.CertFile: chain, out.KeyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), out.CAFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})} {
		if err = os.WriteFile(path, data, 0600); err != nil {
			return nil, err
		}
	}
	err = out.Validate(ip.String())
	if err != nil {
		return nil, err
	}
	return out, nil
}
