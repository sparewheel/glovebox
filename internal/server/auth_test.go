package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/protocol"
)

const testPassword = "correct horse"

func sendAuth(t *testing.T, nc net.Conn, id uint32, password string) protocol.Status {
	t.Helper()

	payload, err := protocol.EncodeRequest(protocol.Auth{Password: password})

	if err != nil {
		t.Fatal(err)
	}

	send(t, nc, id, protocol.OpAuth, payload)

	return protocol.Status(receive(t, nc).Code)
}

func TestAuth(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{Password: testPassword})
	nc := dialHandshake(t, addr)

	send(t, nc, 1, protocol.OpPing, nil)

	if got := protocol.Status(receive(t, nc).Code); got != protocol.StatusUnauthorized {
		t.Fatalf("ping before AUTH: got %s", got)
	}

	if got := sendAuth(t, nc, 2, testPassword); got != protocol.StatusOK {
		t.Fatalf("AUTH: got %s", got)
	}

	send(t, nc, 3, protocol.OpPing, nil)

	if got := protocol.Status(receive(t, nc).Code); got != protocol.StatusOK {
		t.Fatalf("ping after AUTH: got %s", got)
	}
}

func TestWrongPasswordClosesConnection(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{Password: testPassword})
	nc := dialHandshake(t, addr)

	if got := sendAuth(t, nc, 1, "wrong"); got != protocol.StatusUnauthorized {
		t.Fatalf("got %s", got)
	}

	waitClosed(t, nc)
}

func TestLargeFrameBeforeAuth(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{Password: testPassword})
	nc := dialHandshake(t, addr)

	if _, err := io.WriteString(nc, "\x00\x10\x00\x00"); err != nil {
		t.Fatal(err)
	}

	waitClosed(t, nc)
}

func TestAuthTimeout(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{Password: testPassword, HandshakeTimeout: 100 * time.Millisecond})

	waitClosed(t, dialHandshake(t, addr))
}

func TestAuthWithoutPassword(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{})

	if got := sendAuth(t, dialHandshake(t, addr), 1, "any"); got != protocol.StatusOK {
		t.Fatalf("got %s", got)
	}
}

func TestClientWithTLS(t *testing.T) {
	cert, pool := newCertificate(t)
	ctx := t.Context()

	_, addr := startServer(t, echoHandler, Config{
		Password: testPassword,
		TLS:      &tls.Config{Certificates: []tls.Certificate{cert}},
	})

	d := client.Dialer{Password: testPassword, TLS: &tls.Config{RootCAs: pool}}
	c, err := d.Dial(ctx, addr)

	if err != nil {
		t.Fatal(err)
	}

	defer c.Close()

	if value, err := c.Get(ctx, "a"); err != nil || string(value) != "a" {
		t.Fatalf("get: got %q, %v", value, err)
	}

	sub, err := c.NewSubscriber(ctx, "news")

	if err != nil {
		t.Fatal(err)
	}

	defer sub.Close()

	if n, err := c.Publish(ctx, "news", []byte("hello")); err != nil || n != 1 {
		t.Fatalf("publish: got %d, %v", n, err)
	}

	select {
	case m := <-sub.Messages():
		if string(m.Payload) != "hello" {
			t.Fatalf("got message %q", m.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}

	d.Password = "wrong"

	var reqErr *client.Error

	if _, err := d.Dial(ctx, addr); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusUnauthorized {
		t.Fatalf("wrong password: got %v", err)
	}

	d = client.Dialer{Password: testPassword, TLS: &tls.Config{RootCAs: x509.NewCertPool()}}

	if c, err := d.Dial(ctx, addr); err == nil {
		c.Close()
		t.Fatal("connected to a server with an unknown certificate")
	}
}

func TestListenPublic(t *testing.T) {
	cert, _ := newCertificate(t)
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}}

	tests := []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"password only", Config{Password: "x"}, false},
		{"TLS only", Config{TLS: tlsConfig}, false},
		{"plaintext without password", Config{AllowPlaintext: true}, false},
		{"password and TLS", Config{Password: "x", TLS: tlsConfig}, true},
		{"password and plaintext", Config{Password: "x", AllowPlaintext: true}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.Logger = slog.New(slog.DiscardHandler)
			ln, err := tt.cfg.Listen("0.0.0.0:0")

			if err == nil {
				ln.Close()
			}

			if (err == nil) != tt.ok {
				t.Fatalf("got %v, want success: %v", err, tt.ok)
			}
		})
	}
}

/*
newCertificate makes a certificate for 127.0.0.1 and a pool that trusts it.
*/
func newCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)

	if err != nil {
		t.Fatal(err)
	}

	cert, err := x509.ParseCertificate(der)

	if err != nil {
		t.Fatal(err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(cert)

	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
