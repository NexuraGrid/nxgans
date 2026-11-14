package ssh_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// A host trusted only through an @cert-authority line presents a host
// certificate signed by that CA (sshd with HostKey + HostCertificate).
func TestDialTrustsHostCertificateFromCertAuthority(t *testing.T) {
	dir := t.TempDir()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := gossh.MarshalPrivateKey(priv, "")
	keyFile := filepath.Join(dir, "id")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	client, _ := gossh.NewSignerFromKey(priv)

	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := gossh.NewSignerFromKey(caPriv)
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	host, _ := gossh.NewSignerFromKey(hostPriv)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	h, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	cert := &gossh.Certificate{Key: host.PublicKey(), CertType: gossh.HostCert,
		ValidPrincipals: []string{h}, ValidBefore: gossh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	certSigner, _ := gossh.NewCertSigner(cert, host)
	cfg := &gossh.ServerConfig{PublicKeyCallback: func(_ gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
		if string(k.Marshal()) == string(client.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, os.ErrPermission
	}}
	cfg.AddHostKey(host)
	cfg.AddHostKey(certSigner)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn, cfg)
		}
	}()

	known := filepath.Join(dir, "known_hosts")
	line := "@cert-authority [" + h + "]:" + portStr + " " + string(gossh.MarshalAuthorizedKey(ca.PublicKey()))
	os.WriteFile(known, []byte(line), 0o600)

	tr, err := nxssh.Dial(context.Background(), nxssh.Config{Address: h, Port: port, User: "admin", KeyFile: keyFile, KnownHostsFile: known})
	if err != nil {
		t.Fatalf("a host certificate signed by a trusted @cert-authority must be accepted: %v", err)
	}
	tr.Close()
}
