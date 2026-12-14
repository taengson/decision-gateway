package desktop

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"decision-gateway/internal/apikey"
)

const vaultIterations = 600000
const vaultLimit = 1024 * 1024
const vaultAAD = "decision-gateway-vault:v1:pbkdf2-sha256:aes-256-gcm"

var errVaultLocked = errors.New("API 키 보관함을 먼저 잠금 해제하세요")

type vaultFile struct {
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       []byte `json:"salt"`
	KeyNonce   []byte `json:"key_nonce"`
	WrappedKey []byte `json:"wrapped_key"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}
type vaultSession struct {
	key  []byte
	disk vaultFile
	keys map[string]string
}
type vaultAttempts struct {
	Failures int       `json:"failures"`
	RetryAt  time.Time `json:"retry_at"`
}
type VaultState struct {
	Exists       bool      `json:"exists"`
	Unlocked     bool      `json:"unlocked"`
	Failures     int       `json:"failures"`
	RetryAt      time.Time `json:"retry_at"`
	ResetAllowed bool      `json:"reset_allowed"`
}

func (m *Manager) vaultPath() string    { return filepath.Join(m.dir, "vault.json") }
func (m *Manager) attemptsPath() string { return filepath.Join(m.dir, "vault-attempts.json") }
func (m *Manager) vaultTime() time.Time {
	if m.vaultNow != nil {
		return m.vaultNow()
	}
	return time.Now()
}
func (m *Manager) loadAttempts() (vaultAttempts, error) {
	var a vaultAttempts
	b, err := readBounded(m.attemptsPath(), 4096)
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil || json.Unmarshal(b, &a) != nil || a.Failures < 0 || a.Failures > 10 {
		return a, errors.New("보관함 재시도 상태를 읽지 못했습니다")
	}
	return a, nil
}
func (m *Manager) saveAttempts(a vaultAttempts) error {
	b, _ := json.Marshal(a)
	if err := atomicFile(m.attemptsPath(), b); err != nil {
		return errors.New("보관함 재시도 상태를 저장하지 못했습니다")
	}
	return nil
}
func (m *Manager) VaultState() (VaultState, error) {
	m.op.Lock()
	defer m.op.Unlock()
	_, err := os.Stat(m.vaultPath())
	if err != nil && !os.IsNotExist(err) {
		return VaultState{}, errors.New("보관함 파일을 확인하지 못했습니다")
	}
	a, e := m.loadAttempts()
	if e != nil {
		return VaultState{}, e
	}
	return VaultState{Exists: err == nil, Unlocked: m.vault != nil, Failures: a.Failures, RetryAt: a.RetryAt, ResetAllowed: err == nil && m.vault == nil && a.Failures >= 10}, nil
}
func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("file size limit")
	}
	return b, nil
}
func vaultGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func randomBytes(n int) ([]byte, error) { b := make([]byte, n); _, err := rand.Read(b); return b, err }
func sealVault(key, plain []byte, role string) ([]byte, []byte, error) {
	gcm, err := vaultGCM(key)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, nil, err
	}
	return nonce, gcm.Seal(nil, nonce, plain, []byte(vaultAAD+role)), nil
}
func wrapVaultKey(password string, key []byte) (vaultFile, error) {
	if utf8.RuneCountInString(password) < 8 || len(password) > 1024 {
		return vaultFile{}, errors.New("보관함 비밀번호는 8자 이상, 1024바이트 이하여야 합니다")
	}
	salt, err := randomBytes(32)
	if err != nil {
		return vaultFile{}, err
	}
	wrapping, err := pbkdf2.Key(sha256.New, password, salt, vaultIterations, 32)
	if err != nil {
		return vaultFile{}, err
	}
	defer clear(wrapping)
	nonce, wrapped, err := sealVault(wrapping, key, ":key")
	if err != nil {
		return vaultFile{}, err
	}
	return vaultFile{Version: 1, KDF: "pbkdf2-hmac-sha256", Iterations: vaultIterations, Salt: salt, KeyNonce: nonce, WrappedKey: wrapped}, nil
}
func (v *vaultSession) erase() { clear(v.key); clear(v.keys) }
func (m *Manager) writeVault(v *vaultSession) error {
	plain, err := json.Marshal(v.keys)
	if err != nil {
		return err
	}
	defer clear(plain)
	if len(plain) > vaultLimit/2 {
		return errors.New("보관함 크기 제한을 초과했습니다")
	}
	disk := v.disk
	disk.Nonce, disk.Ciphertext, err = sealVault(v.key, plain, ":data")
	if err != nil {
		return err
	}
	b, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	if err = atomicFile(m.vaultPath(), b); err != nil {
		return errors.New("보관함 저장 실패")
	}
	v.disk = disk
	return nil
}
func (m *Manager) CreateVault(password string) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("manager closed")
	}
	if _, err := os.Stat(m.vaultPath()); !os.IsNotExist(err) {
		return errors.New("보관함이 이미 있거나 파일을 확인할 수 없습니다")
	}
	key, err := randomBytes(32)
	if err != nil {
		return err
	}
	disk, err := wrapVaultKey(password, key)
	if err != nil {
		clear(key)
		return err
	}
	v := &vaultSession{key: key, disk: disk, keys: map[string]string{}}
	if err = m.saveAttempts(vaultAttempts{}); err != nil {
		v.erase()
		return err
	}
	if err = m.writeVault(v); err != nil {
		v.erase()
		return err
	}
	m.vault = v
	return nil
}
func retryDelay(failures int) time.Duration {
	seconds := []int{0, 1, 1, 5, 10, 20, 40, 80, 160, 300, 900}
	if failures > 10 {
		failures = 10
	}
	return time.Duration(seconds[failures]) * time.Second
}
func (m *Manager) badPassword(a vaultAttempts) error {
	if a.Failures < 10 {
		a.Failures++
	}
	a.RetryAt = m.vaultTime().Add(retryDelay(a.Failures))
	if err := m.saveAttempts(a); err != nil {
		return err
	}
	return errors.New("비밀번호가 틀렸거나 보관함의 키 정보가 손상되었습니다. 대기 후 다시 입력하세요")
}
func (m *Manager) unlockVault(password string) error {
	if m.closed {
		return errors.New("manager closed")
	}
	a, err := m.loadAttempts()
	if err != nil {
		return err
	}
	if m.vaultTime().Before(a.RetryAt) {
		return errors.New("재입력 대기 시간이 남아 있습니다")
	}
	if len(password) > 1024 {
		return errors.New("비밀번호 길이 제한 초과")
	}
	b, err := readBounded(m.vaultPath(), vaultLimit)
	if err != nil {
		return errors.New("보관함을 읽지 못했습니다")
	}
	var disk vaultFile
	if json.Unmarshal(b, &disk) != nil || disk.Version != 1 || disk.KDF != "pbkdf2-hmac-sha256" || disk.Iterations != vaultIterations || len(disk.Salt) != 32 || len(disk.KeyNonce) != 12 || len(disk.WrappedKey) != 48 || len(disk.Nonce) != 12 || len(disk.Ciphertext) < 16 {
		return errors.New("지원하지 않거나 손상된 보관함 파일")
	}
	wrapping, err := pbkdf2.Key(sha256.New, password, disk.Salt, disk.Iterations, 32)
	if err != nil {
		return errors.New("잠금 해제 실패")
	}
	defer clear(wrapping)
	gcm, _ := vaultGCM(wrapping)
	key, err := gcm.Open(nil, disk.KeyNonce, disk.WrappedKey, []byte(vaultAAD+":key"))
	if err != nil {
		return m.badPassword(a)
	}
	gcm, err = vaultGCM(key)
	if err != nil {
		clear(key)
		return errors.New("손상된 보관함 키")
	}
	plain, err := gcm.Open(nil, disk.Nonce, disk.Ciphertext, []byte(vaultAAD+":data"))
	if err != nil {
		clear(key)
		return errors.New("보관함 데이터가 손상되었습니다")
	}
	defer clear(plain)
	keys := map[string]string{}
	if json.Unmarshal(plain, &keys) != nil || keys == nil {
		clear(key)
		return errors.New("손상된 보관함 내용")
	}
	for ref, value := range keys {
		if strings.HasPrefix(ref, "access:") && len(ref) == 39 && isHex(strings.TrimPrefix(ref, "access:")) {
			var entries []struct {
				Name    string `json:"name"`
				Address string `json:"address"`
				Mask    string `json:"mask,omitempty"`
				Enabled bool   `json:"enabled"`
			}
			if json.Unmarshal([]byte(value), &entries) == nil && len(entries) <= 256 {
				continue
			}
		}
		normalized, e := apikey.Normalize(value)
		if len(ref) != 32 || !isHex(ref) || e != nil || normalized != value {
			clear(key)
			clear(keys)
			return errors.New("손상된 보관함 내용")
		}
	}
	if err = m.saveAttempts(vaultAttempts{}); err != nil {
		clear(key)
		clear(keys)
		return err
	}
	if m.vault != nil {
		m.vault.erase()
	}
	m.vault = &vaultSession{key: key, disk: disk, keys: keys}
	return nil
}
func (m *Manager) UnlockVault(password string) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.unlockVault(password)
}
func (m *Manager) LockVault() {
	m.op.Lock()
	defer m.op.Unlock()
	if m.vault != nil {
		m.vault.erase()
		m.vault = nil
	}
}
func (m *Manager) ChangeVaultPassword(current, password string) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.unlockVault(current); err != nil {
		return err
	}
	disk, err := wrapVaultKey(password, m.vault.key)
	if err != nil {
		return err
	}
	// The payload key/ciphertext stay unchanged. Only the password envelope changes.
	disk.Nonce = m.vault.disk.Nonce
	disk.Ciphertext = m.vault.disk.Ciphertext
	b, err := json.Marshal(disk)
	if err != nil {
		return err
	}
	if err = atomicFile(m.vaultPath(), b); err != nil {
		return errors.New("새 보관함 비밀번호를 저장하지 못했습니다")
	}
	m.vault.disk = disk
	return nil
}
func (m *Manager) readVaultKey(ref string) (string, error) {
	if m.vault == nil {
		return "", errVaultLocked
	}
	key, ok := m.vault.keys[ref]
	if !ok {
		return "", errors.New("보관함에서 API 키를 찾지 못했습니다")
	}
	return key, nil
}

// RevealVaultKey authenticates every disclosure, even in an unlocked session.
// It shares the persisted failure/cooldown policy with unlocking and never logs
// or persists the returned plaintext. The GUI controls its short display lifetime.
func (m *Manager) RevealVaultKey(ref, password string) (string, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed || m.vault == nil {
		return "", errVaultLocked
	}
	if len(ref) != 32 || !isHex(ref) {
		return "", errors.New("잘못된 API 키 참조입니다")
	}
	if _, ok := m.vault.keys[ref]; !ok {
		return "", errors.New("보관함에서 API 키를 찾지 못했습니다")
	}
	if err := m.unlockVault(password); err != nil {
		return "", err
	}
	return m.readVaultKey(ref)
}

func (m *Manager) StoreVaultKey(value string) (string, error) {
	m.op.Lock()
	defer m.op.Unlock()
	return m.storeVaultKey(value)
}

func (m *Manager) storeVaultKey(value string) (string, error) {
	if m.closed || m.vault == nil {
		return "", errVaultLocked
	}
	value, err := apikey.Normalize(value)
	if err != nil {
		return "", err
	}
	id, err := randomBytes(16)
	if err != nil {
		return "", err
	}
	ref := hex.EncodeToString(id)
	m.vault.keys[ref] = value
	if err = m.writeVault(m.vault); err != nil {
		delete(m.vault.keys, ref)
		return "", err
	}
	return ref, nil
}

// SaveVaultAPIKey stores a key and its service reference in one UI operation.
// Failed config validation never replaces the saved service's reference.
func (m *Manager) SaveVaultAPIKey(c Config, index int, value string) (Config, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed || m.vault == nil {
		return Config{}, errVaultLocked
	}
	if index < 0 || index >= len(c.Mappings) || c.Mappings[index].Type != "api" {
		return Config{}, ErrInvalid
	}
	ref, err := m.storeVaultKey(value)
	if err != nil {
		return Config{}, err
	}
	next := c
	next.Mappings = append([]Mapping(nil), c.Mappings...)
	next.Mappings[index].APIKeyVaultRef = ref
	next.Mappings[index].APIKeyRef = ""
	next.Mappings[index].APIKeyFile = ""
	if err = m.save(next); err != nil {
		delete(m.vault.keys, ref)
		if cleanupErr := m.writeVault(m.vault); cleanupErr != nil {
			return Config{}, errors.New("서비스 연결 저장에 실패했습니다. 연결되지 않은 암호화 키가 보관함에 남을 수 있습니다")
		}
		return Config{}, err
	}
	return next, nil
}

// Reset is deliberately gated on ten failures AND an explicit typed confirmation.
// It stops the child, removes saved secret references and recovery targets, then
// deletes only our encrypted vault. No Keychain entries or external files change.
func (m *Manager) ResetVault(confirmation string) (Config, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return Config{}, errors.New("manager closed")
	}
	a, err := m.loadAttempts()
	if err != nil {
		return Config{}, err
	}
	if a.Failures < 10 || m.vault != nil || confirmation != "보관함 삭제" {
		return Config{}, errors.New("10회 실패 후 삭제 확인 문구를 입력해야 초기화할 수 있습니다")
	}
	if _, err = os.Stat(m.vaultPath()); err != nil {
		return Config{}, errors.New("삭제할 보관함을 찾지 못했습니다")
	}
	c := NewConfig()
	if m.manifest.Current != nil {
		c, err = m.readVersion(m.manifest.Current)
		if err != nil {
			return Config{}, err
		}
	}
	for i := range c.Mappings {
		c.Mappings[i].APIKeyVaultRef = ""
		c.Mappings[i].APIKeyRef = ""
		c.Mappings[i].APIKeyFile = ""
	}
	v, err := m.writeVersion(c)
	if err != nil {
		return Config{}, err
	}
	before := m.manifest
	m.stop()
	m.manifest = manifest{Current: v}
	if err = m.persist(); err != nil {
		m.manifest = before
		return Config{}, errors.New("설정 초기화 실패. 보관함은 유지됩니다")
	}
	if err = os.Remove(m.vaultPath()); err != nil {
		m.manifest = before
		_ = m.persist()
		return Config{}, errors.New("보관함 삭제 실패")
	}
	// Sync the containing directory so the deletion survives a normal restart.
	if dir, e := os.Open(m.dir); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	m.mu.Lock()
	m.state = Stopped
	m.syncMirrorsLocked()
	m.mu.Unlock()
	if err = m.saveAttempts(vaultAttempts{}); err != nil {
		return c, errors.New("보관함은 삭제했지만 재시도 상태 초기화에 실패했습니다. 앱을 다시 여세요")
	}
	return c, nil
}

// Unix passes referenced keys on fd 3; Windows sends a bounded frame over
// stdin, which then remains open for parent-liveness tracking. Secrets never
// appear in arguments, environment variables, version files, or stdout.
func (m *Manager) secretPipe(cmd *exec.Cmd, c Config) (func(), []byte, error) {
	keys := map[string]string{}
	for _, mapping := range c.Mappings {
		if mapping.APIKeyRef != "" {
			return nil, nil, errors.New("기존 Keychain 참조가 있습니다. 서비스 설정에서 API 키를 새로 입력하세요")
		}
		if mapping.APIKeyVaultRef != "" {
			value, err := m.readVaultKey(mapping.APIKeyVaultRef)
			if err != nil {
				return nil, nil, err
			}
			keys[mapping.APIKeyVaultRef] = value
		}
	}
	if len(keys) == 0 {
		return func() {}, nil, nil
	}
	b, err := json.Marshal(keys)
	clear(keys)
	if err != nil || len(b) > vaultLimit/2 {
		clear(b)
		return nil, nil, errors.New("API 키 전달 크기 제한 초과")
	}
	if runtime.GOOS == "windows" {
		cmd.Args = append(cmd.Args, "-secrets-stdin")
		return func() { clear(b) }, b, nil
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		clear(b)
		return nil, nil, errors.New("API 키 전달 파이프 생성 실패")
	}
	cmd.ExtraFiles = []*os.File{reader}
	cmd.Args = append(cmd.Args, "-secrets-fd=3")
	done := make(chan struct{})
	go func() { defer close(done); defer clear(b); defer writer.Close(); _, _ = writer.Write(b) }()
	return func() { reader.Close(); writer.Close(); <-done }, nil, nil
}
