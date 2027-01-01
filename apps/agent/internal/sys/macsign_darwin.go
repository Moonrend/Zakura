package sys

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/ebitengine/purego"
)

// Keep the signing identity outside both the replaceable bundle and its backup.
// The certificate is local to this installation and is never added to a trust store.
type macSigningIdentity struct {
	Certificate []byte
	PrivateKey  []byte
}

func newMacSigningIdentity() (macSigningIdentity, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return macSigningIdentity{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		Subject:     pkix.Name{CommonName: "Zakura Runner " + rand.Text()},
		NotBefore:   now.Add(-time.Hour),
		NotAfter:    now.AddDate(30, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return macSigningIdentity{}, err
	}
	return macSigningIdentity{cert, x509.MarshalPKCS1PrivateKey(key)}, nil
}

// macOS checks the previous designated requirement on update. Only legacy
// ad-hoc bundles (whose requirement is the old executable hash) can migrate.
func macRequirement(ctx context.Context, bundle string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--display", "--verbose=2", "-r-", bundle).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("无法检查 Runner 签名身份: %w", err)
	}
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line == "Signature=adhoc" {
			return "", nil
		}
		if req, ok := strings.CutPrefix(line, "designated => "); ok && strings.HasPrefix(req, `identifier "dev.zakura.runner" and certificate leaf = H"`) {
			return req, nil
		}
	}
	return "", errors.New("无法确认 Runner 签名身份")
}

// An old updater wraps even the first fixed release with an ad-hoc signature.
// Advertise this only for a verified, running menu app on its original path.
func needsMacSigningMigration(bin, running string) bool {
	bundle := menuBundle(bin)
	if bundle == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := macRequirement(ctx, bundle)
	return err == nil && req == "" && validSHA256(installedRelease(bin, running))
}

func signMacBundle(ctx context.Context, root *os.Root, bundle, installed string, firstInstall bool) error {
	var previous string
	var err error
	if !firstInstall {
		previous, err = macRequirement(ctx, installed)
		if err != nil {
			return err
		}
	}
	var id macSigningIdentity
	info, err := root.Lstat(macSigningFile)
	if os.IsNotExist(err) && previous == "" {
		id, err = newMacSigningIdentity()
		if err == nil {
			err = statefs.Write(root, macSigningFile, id, false)
		}
	} else if err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return errors.New("Runner 本机签名文件权限不安全")
		}
		err = statefs.Read(root, macSigningFile, &id)
	}
	defer clear(id.PrivateKey)
	if err != nil {
		return fmt.Errorf("无法读取或保存 Runner 本机签名身份: %w", err)
	}
	if len(id.Certificate) == 0 || len(id.PrivateKey) == 0 {
		return errors.New("Runner 本机签名身份不完整")
	}
	if err := id.sign(bundle); err != nil {
		return err
	}
	next, err := macRequirement(ctx, bundle)
	if err != nil {
		return err
	}
	if next == "" || previous != "" && previous != next {
		return errors.New("Runner 签名身份已变化，已保留原应用")
	}
	return codesign(ctx, "--verify", "--strict", "-R="+next, bundle)
}

// Use Security.framework in memory. A launchd update must not prompt for a
// login keychain, modify the keychain search list or invoke developer tools.
type macSecurity struct {
	CFDataCreate                            func(uintptr, *byte, int) uintptr
	CFDictionaryCreate                      func(uintptr, *uintptr, *uintptr, int, uintptr, uintptr) uintptr
	CFURLCreateFromFileSystemRepresentation func(uintptr, string, int, bool) uintptr
	CFRelease                               func(uintptr)
	SecCertificateCreateWithData            func(uintptr, uintptr) uintptr
	SecKeyCreateWithData                    func(uintptr, uintptr, uintptr) uintptr
	SecIdentityCreate                       func(uintptr, uintptr, uintptr) uintptr
	SecStaticCodeCreateWithPath             func(uintptr, uint32, *uintptr) int32
	SecCodeSignerCreate                     func(uintptr, uint32, *uintptr) int32
	SecCodeSignerAddSignature               func(uintptr, uintptr, uint32) int32
	SecAttrKeyType, SecAttrKeyTypeRSA       uintptr
	SecAttrKeyClass, SecAttrKeyClassPrivate uintptr
	SecCodeSignerIdentity                   uintptr
}

var loadMacSecurity = sync.OnceValues(func() (*macSecurity, error) {
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	var lookup func(uintptr, string) *uintptr
	purego.RegisterLibFunc(&lookup, purego.RTLD_DEFAULT, "dlsym")
	api := &macSecurity{}
	fields := reflect.ValueOf(api).Elem()
	for i := range fields.NumField() {
		name := fields.Type().Field(i).Name
		field := fields.Field(i)
		if field.Kind() == reflect.Func {
			addr, err := purego.Dlsym(lib, name)
			if err != nil {
				return nil, err
			}
			purego.RegisterFunc(field.Addr().Interface(), addr)
		} else {
			ptr := lookup(lib, "k"+name)
			if ptr == nil {
				return nil, fmt.Errorf("missing Security.framework symbol %s", name)
			}
			field.SetUint(uint64(*ptr))
		}
	}
	return api, nil
})

func (id macSigningIdentity) sign(bundle string) error {
	s, err := loadMacSecurity()
	if err != nil {
		return err
	}
	certData := s.CFDataCreate(0, &id.Certificate[0], len(id.Certificate))
	defer s.CFRelease(certData)
	cert := s.SecCertificateCreateWithData(0, certData)
	if cert == 0 {
		return errors.New("Runner 签名证书无效")
	}
	defer s.CFRelease(cert)
	keyData := s.CFDataCreate(0, &id.PrivateKey[0], len(id.PrivateKey))
	defer s.CFRelease(keyData)
	keys := [...]uintptr{s.SecAttrKeyType, s.SecAttrKeyClass}
	values := [...]uintptr{s.SecAttrKeyTypeRSA, s.SecAttrKeyClassPrivate}
	attrs := s.CFDictionaryCreate(0, &keys[0], &values[0], len(keys), 0, 0)
	defer s.CFRelease(attrs)
	key := s.SecKeyCreateWithData(keyData, attrs, 0)
	if key == 0 {
		return errors.New("Runner 签名密钥无效")
	}
	defer s.CFRelease(key)
	identity := s.SecIdentityCreate(0, cert, key)
	if identity == 0 {
		return errors.New("Runner 签名身份无效")
	}
	defer s.CFRelease(identity)
	params := s.CFDictionaryCreate(0, &s.SecCodeSignerIdentity, &identity, 1, 0, 0)
	defer s.CFRelease(params)
	var signer, code uintptr
	if status := s.SecCodeSignerCreate(params, 0, &signer); status != 0 {
		return fmt.Errorf("无法创建 Runner 签名器: %d", status)
	}
	defer s.CFRelease(signer)
	url := s.CFURLCreateFromFileSystemRepresentation(0, bundle, len(bundle), true)
	defer s.CFRelease(url)
	if status := s.SecStaticCodeCreateWithPath(url, 0, &code); status != 0 {
		return fmt.Errorf("无法打开 Runner 应用: %d", status)
	}
	defer s.CFRelease(code)
	if status := s.SecCodeSignerAddSignature(signer, code, 0); status != 0 {
		return fmt.Errorf("Runner 本机签名失败: %d", status)
	}
	return nil
}
