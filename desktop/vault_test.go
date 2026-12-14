package desktop

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testPassword = "vault-test-password-1234"
const testSecret = "sk-vault-sensitive-test-key"

func vaultManager(t *testing.T) *Manager {
	t.Helper()
	m, err := OpenAt(filepath.Join(t.TempDir(), "unused-cli"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown(true) })
	return m
}
func TestVaultPasswordMinimumEightCharacters(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault("1234567"); err == nil {
		t.Fatal("seven-character password accepted")
	}
	if err := m.CreateVault("eight-ok"); err != nil {
		t.Fatal(err)
	}
	if err := m.ChangeVaultPassword("eight-ok", "1234567"); err == nil {
		t.Fatal("short replacement accepted")
	}
	if err := m.ChangeVaultPassword("eight-ok", "new8pass"); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	if err := m.UnlockVault("new8pass"); err != nil {
		t.Fatal(err)
	}
}

func TestVaultEncryptedRoundTripAndPasswordChange(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(m.vaultPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(before, []byte(testSecret)) || bytes.Contains(before, []byte(testPassword)) {
		t.Fatal("plaintext persisted")
	}
	info, _ := os.Stat(m.vaultPath())
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file permissions")
	}
	dir, _ := os.Stat(m.dir)
	if runtime.GOOS != "windows" && dir.Mode().Perm() != 0700 {
		t.Fatal("unsafe directory permissions")
	}
	var old vaultFile
	_ = json.Unmarshal(before, &old)
	nextPassword := "different-test-password-5678"
	if err = m.ChangeVaultPassword(testPassword, nextPassword); err != nil {
		t.Fatal(err)
	}
	changed, _ := os.ReadFile(m.vaultPath())
	var updated vaultFile
	_ = json.Unmarshal(changed, &updated)
	if !bytes.Equal(old.Ciphertext, updated.Ciphertext) || bytes.Equal(old.WrappedKey, updated.WrappedKey) {
		t.Fatal("password change must rewrap only the data key")
	}
	m.LockVault()
	if _, err = m.StoreVaultKey("another-key"); err == nil {
		t.Fatal("locked write accepted")
	}
	if err = m.UnlockVault(nextPassword); err != nil {
		t.Fatal(err)
	}
	value, err := m.readVaultKey(ref)
	if err != nil || value != testSecret {
		t.Fatal("key lost after rewrap")
	}
	m.LockVault()
	if err = m.UnlockVault(testPassword); err == nil {
		t.Fatal("old password still works")
	}
}
func TestVaultAttemptsPersistAndResetNeedsTenFailuresAndConfirmation(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	c := config("127.0.0.1:4040")
	c.Mappings[0].APIKeyVaultRef = ref
	v, err := m.writeVersion(c)
	if err != nil {
		t.Fatal(err)
	}
	m.manifest = manifest{Current: v, Ready: v, PrevReady: v}
	if err = m.persist(); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	now := time.Now()
	m.vaultNow = func() time.Time { return now }
	if _, err = m.ResetVault("보관함 삭제"); err == nil {
		t.Fatal("early reset allowed")
	}
	for i := 1; i <= 10; i++ {
		if err = m.UnlockVault("wrong-password"); err == nil {
			t.Fatal("bad password accepted")
		}
		state, e := m.VaultState()
		if e != nil {
			t.Fatal(e)
		}
		if state.Failures != i || state.ResetAllowed != (i >= 10) {
			t.Fatalf("wrong state after %d failures: %+v", i, state)
		}
		if state.RetryAt.Sub(now) != retryDelay(i) {
			t.Fatal("incorrect retry delay")
		}
		if err = m.UnlockVault(testPassword); err == nil {
			t.Fatal("cooldown bypass")
		}
		a, _ := m.loadAttempts()
		if a.Failures != i {
			t.Fatal("blocked attempt counted")
		}
		now = state.RetryAt.Add(time.Millisecond)
	}
	if _, err = os.Stat(m.vaultPath()); err != nil {
		t.Fatal("vault auto-deleted")
	}
	dir, cli := m.dir, m.cli
	if err = m.Shutdown(true); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenAt(cli, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Shutdown(true)
	state, err := reopened.VaultState()
	if err != nil || !state.ResetAllowed || state.Failures != 10 {
		t.Fatal("attempts lost on restart")
	}
	if _, err = reopened.ResetVault("wrong confirmation"); err == nil {
		t.Fatal("confirmation bypass")
	}
	got, err := reopened.ResetVault("보관함 삭제")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mappings[0].TargetURL != c.Mappings[0].TargetURL || got.Mappings[0].APIKeyVaultRef != "" {
		t.Fatal("reset failed to preserve service or clear key")
	}
	if reopened.manifest.Ready != nil || reopened.manifest.PrevReady != nil {
		t.Fatal("old vault recovery target survived reset")
	}
	if _, err = os.Stat(reopened.vaultPath()); !os.IsNotExist(err) {
		t.Fatal("vault not deleted")
	}
	if err = reopened.CreateVault("brand-new-vault-password"); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.readVaultKey(ref); err == nil {
		t.Fatal("old key survived reset")
	}
}
func TestVaultSuccessfulUnlockClearsFailuresAndCorruptDataIsNotPasswordFailure(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	now := time.Now()
	m.vaultNow = func() time.Time { return now }
	_ = m.UnlockVault("wrong")
	a, _ := m.loadAttempts()
	now = a.RetryAt.Add(time.Second)
	if err := m.UnlockVault(testPassword); err != nil {
		t.Fatal(err)
	}
	state, _ := m.VaultState()
	if state.Failures != 0 || state.ResetAllowed {
		t.Fatal("failures not cleared")
	}
	m.LockVault()
	b, _ := os.ReadFile(m.vaultPath())
	var disk vaultFile
	_ = json.Unmarshal(b, &disk)
	disk.Ciphertext[0] ^= 1
	b, _ = json.Marshal(disk)
	_ = os.WriteFile(m.vaultPath(), b, 0600)
	if err := m.UnlockVault(testPassword); err == nil {
		t.Fatal("tampering accepted")
	}
	state, _ = m.VaultState()
	if state.Failures != 0 || state.Unlocked {
		t.Fatal("data corruption treated as password attempt")
	}
}
func TestVaultPipeCheckStartRestartAndNoSecretFiles(t *testing.T) {
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if err = m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	c := config(freePort(t))
	c.Mappings = []Mapping{{Prefix: "/api", Type: "api", TargetURL: "https://127.0.0.1:1", APIKeyVaultRef: ref}}
	if err = m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	if err = m.Restart(true); err == nil {
		t.Fatal("restart allowed while locked")
	}
	if m.ViewState().State != Running {
		t.Fatal("lock stopped running gateway")
	}
	if err = m.UnlockVault(testPassword); err != nil {
		t.Fatal(err)
	}
	if err = m.Restart(true); err != nil {
		t.Fatal(err)
	}
	_ = filepath.WalkDir(m.dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() {
			b, _ := os.ReadFile(path)
			if bytes.Contains(b, []byte(testSecret)) || bytes.Contains(b, []byte(testPassword)) {
				t.Errorf("plaintext in %s", d.Name())
			}
		}
		return nil
	})
	legacy := c
	legacy.Mappings = append([]Mapping(nil), c.Mappings...)
	legacy.Mappings[0].APIKeyVaultRef = ""
	legacy.Mappings[0].APIKeyRef = strings.Repeat("a", 32)
	if err = m.Check(legacy); err == nil || !strings.Contains(err.Error(), "새로 입력") {
		t.Fatal("legacy Keychain was not rejected before spawning child")
	}
}

func TestVaultRevealRequiresFreshAuthenticationAndSharesCooldown(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m.vaultNow = func() time.Time { return now }
	// A cached unlocked session alone must never disclose a value.
	for failure := 1; failure <= 10; failure++ {
		value, e := m.RevealVaultKey(ref, "wrong-password")
		if e == nil || value != "" {
			t.Fatal("secret disclosed without reauthentication")
		}
		state, e := m.VaultState()
		if e != nil || state.Failures != failure {
			t.Fatalf("reveal bypassed shared failures: %+v %v", state, e)
		}
		if value, e = m.RevealVaultKey(ref, testPassword); e == nil || value != "" {
			t.Fatal("correct password bypassed cooldown")
		}
		now = state.RetryAt.Add(time.Millisecond)
	}
	// Reauthentication reopens the encrypted file, rather than trusting cache.
	m.vault.keys[ref] = "stale-session-value"
	value, err := m.RevealVaultKey(ref, testPassword)
	if err != nil || value != testSecret {
		t.Fatal("authenticated disk value was not returned")
	}
	state, _ := m.VaultState()
	if state.Failures != 0 {
		t.Fatal("successful reauthentication did not clear failures")
	}
	if value, err = m.RevealVaultKey(strings.Repeat("f", 32), testPassword); err == nil || value != "" {
		t.Fatal("missing key accepted")
	}
	m.LockVault()
	if value, err = m.RevealVaultKey(ref, testPassword); err == nil || value != "" {
		t.Fatal("locked vault disclosed key")
	}
}

func TestVaultRevealRejectsTamperedCiphertextWithoutDisclosingCachedKey(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.vaultPath())
	var disk vaultFile
	if err = json.Unmarshal(b, &disk); err != nil {
		t.Fatal(err)
	}
	disk.Ciphertext[0] ^= 1
	b, _ = json.Marshal(disk)
	if err = os.WriteFile(m.vaultPath(), b, 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := m.RevealVaultKey(ref, testPassword); err == nil || value != "" {
		t.Fatal("cached plaintext disclosed despite tampered vault")
	}
}

func TestVaultKeyRegistrationSavesConnectionAndRollsBackFailedConfig(t *testing.T) {
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if err = m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	c := config(freePort(t))
	c.Mappings = []Mapping{{Prefix: "/api", Type: "api", TargetURL: "https://127.0.0.1:1"}}
	if err = m.Save(c); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(); err != nil {
		t.Fatal(err)
	}
	running := m.ViewState().RunningVersion
	got, err := m.SaveVaultAPIKey(c, 0, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mappings[0].APIKeyVaultRef != "" {
		t.Fatal("caller configuration mutated")
	}
	saved, err := m.Saved()
	if err != nil || saved.Mappings[0].APIKeyVaultRef == "" || saved.Mappings[0].APIKeyVaultRef != got.Mappings[0].APIKeyVaultRef {
		t.Fatal("service reference not saved")
	}
	if value, e := m.readVaultKey(got.Mappings[0].APIKeyVaultRef); e != nil || value != testSecret {
		t.Fatal("stored key unavailable")
	}
	state := m.ViewState()
	if state.RunningVersion != running || state.State != Running || !state.PendingApply {
		t.Fatal("key registration interrupted the running gateway")
	}
	beforeFile, beforeKeys := m.manifest.Current.File, len(m.vault.keys)
	bad := got
	bad.Listen = "not-a-listen-address"
	if _, err = m.SaveVaultAPIKey(bad, 0, "new-key-must-not-be-connected"); err == nil {
		t.Fatal("invalid config accepted")
	}
	if m.manifest.Current.File != beforeFile || len(m.vault.keys) != beforeKeys {
		t.Fatal("failed registration changed saved state")
	}
	m.LockVault()
	if err = m.UnlockVault(testPassword); err != nil {
		t.Fatal(err)
	}
	if len(m.vault.keys) != beforeKeys {
		t.Fatal("failed registration left a new key on disk")
	}
}

func TestLockedVaultAllowsCheckAndSaveWithoutChangingKeys(t *testing.T) {
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if err = m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	c := config(freePort(t))
	c.Mappings = []Mapping{{Prefix: "/api", Type: "api", TargetURL: "https://127.0.0.1:1", APIKeyVaultRef: ref}}
	if err = m.Save(c); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	before, err := os.ReadFile(m.vaultPath())
	if err != nil {
		t.Fatal(err)
	}
	c.Mappings = append(c.Mappings, Mapping{Prefix: "/web", Type: "web", TargetURL: "https://portal.example.com/frame.jsp"})
	if err = m.Check(c); err != nil {
		t.Fatalf("edit check unnecessarily unlocked vault: %v", err)
	}
	if err = m.Save(c); err != nil {
		t.Fatalf("edit save unnecessarily unlocked vault: %v", err)
	}
	after, _ := os.ReadFile(m.vaultPath())
	if !bytes.Equal(before, after) {
		t.Fatal("saving settings changed encrypted vault")
	}
	state, _ := m.VaultState()
	if state.Unlocked {
		t.Fatal("save unlocked vault")
	}
	if err = m.Start(); err == nil || !strings.Contains(err.Error(), "잠금 해제") {
		t.Fatalf("start did not require existing key: %v", err)
	}
	if err = m.UnlockVault(testPassword); err != nil {
		t.Fatal(err)
	}
	if err = m.Start(); err != nil {
		t.Fatalf("deferred fingerprint prevents start: %v", err)
	}
}
func TestTargetIssuesDoNotRequireVault(t *testing.T) {
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	c := config(freePort(t))
	c.Mappings[0] = Mapping{Prefix: "/api", Type: "api", TargetURL: "http://192.168.1.2", APIKeyVaultRef: strings.Repeat("a", 32)}
	c.Mappings = append(c.Mappings, Mapping{Prefix: "/bad", TargetURL: "http://domain.example"})
	issues := MappingIssues(c)
	if len(issues) != 1 || issues[0].Index != 1 || issues[0].Field != "target_url" {
		t.Fatal("URL error not attributed to mapping")
	}
	if err = m.Save(c); err == nil || !strings.Contains(err.Error(), "서비스 2 (/bad)") {
		t.Fatalf("vault error masked invalid target: %v", err)
	}
}

func TestLegacyAccessDataPreservedOnUnlock(t *testing.T) {
	m := vaultManager(t)
	if err := m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	key, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	ref := "access:0123456789abcdef0123456789abcdef"
	m.vault.keys[ref] = `[{"name":"office","address":"192.168.1.0/24","enabled":true}]`
	if err = m.writeVault(m.vault); err != nil {
		t.Fatal(err)
	}
	m.LockVault()
	if err = m.UnlockVault(testPassword); err != nil {
		t.Fatal(err)
	}
	if got, err := m.readVaultKey(key); err != nil || got != testSecret {
		t.Fatal("API key lost", err)
	}
	if _, ok := m.vault.keys[ref]; !ok {
		t.Fatal("access policy lost")
	}
}

func TestLegacyAccessSettingProvidesMigrationGuidance(t *testing.T) {
	m := vaultManager(t)
	c := config("127.0.0.1:4040")
	c.Private = &Private{LegacyHTTP: true, AccessPolicyRef: "0123456789abcdef0123456789abcdef", PublicOrigin: "http://127.0.0.1:4040"}
	v, err := m.writeVersion(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.verifyVersion(v); err == nil || !strings.Contains(err.Error(), "접속 허용 목록") {
		t.Fatalf("missing guidance: %v", err)
	}
}

func TestConvertedLANConfigurationStartsWithVaultKey(t *testing.T) {
	m, err := OpenAt(binary(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown(true)
	if err = m.CreateVault(testPassword); err != nil {
		t.Fatal(err)
	}
	ref, err := m.StoreVaultKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	addr := freePort(t)
	c := Config{Listen: addr, LANHTTP: true, Mappings: []Mapping{{Prefix: "/api", Type: "api", TargetURL: "https://api.example.com", APIKeyVaultRef: ref}}}
	if err = m.Apply(c, true); err != nil {
		t.Fatal(err)
	}
	saved, err := m.Saved()
	if err != nil || !saved.LANHTTP || saved.Mappings[0].APIKeyVaultRef != ref {
		t.Fatal(saved, err)
	}
}
