package notify

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
)

func TestWebhook(t *testing.T) {
	var gotCT, gotX string
	var gotBody map[string]any
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT, gotX = r.Header.Get("Content-Type"), r.Header.Get("X-Token")
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	if err := PostWebhook(srv.URL, map[string]any{"a": "b<c"}, map[string]string{"X-Token": "s"}); err != nil {
		t.Fatal(err)
	}
	if gotCT != "application/json" || gotX != "s" || gotBody["a"] != "b<c" {
		t.Errorf("ct=%q x=%q body=%v", gotCT, gotX, gotBody)
	}
	PostWebhook(srv.URL, nil, map[string]string{"content-type": "text/x"})
	if gotCT != "text/x" {
		t.Errorf("ct override: %q", gotCT)
	}
	status = 500
	if err := PostWebhook(srv.URL, map[string]any{}, nil); err == nil {
		t.Error("expected error on 500")
	}
}

func TestEmailIncomplete(t *testing.T) {
	t.Setenv("TEST_SMTP_PW", "")
	err := SendEmail(config.EmailConfig{SMTPHost: "h", SMTPUser: "u", SMTPPasswordEnv: "TEST_SMTP_PW"}, "s", "b")
	if err == nil || err.Error() != "Email config is incomplete" {
		t.Errorf("err = %v", err)
	}
}

type captured struct {
	auth, from string
	rcpt       []string
	data       string
}

// fakeSMTP is a minimal STARTTLS-capable SMTP server.
func fakeSMTP(t *testing.T, mechs string) (port int, got chan captured, cert *x509.Certificate) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ = x509.ParseCertificate(der)
	tlsCert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan captured, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var rw *bufio.ReadWriter
		mk := func(c net.Conn) { rw = bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c)) }
		mk(conn)
		say := func(s string) { rw.WriteString(s + "\r\n"); rw.Flush() }
		line := func() string { l, _ := rw.ReadString('\n'); return strings.TrimRight(l, "\r\n") }
		say("220 fake ESMTP")
		var cp captured
		tlsOn := false
		for {
			l := line()
			if l == "" {
				return
			}
			up := strings.ToUpper(l)
			switch {
			case strings.HasPrefix(up, "EHLO"):
				if tlsOn {
					rw.WriteString("250-fake\r\n250-AUTH " + mechs + "\r\n250 8BITMIME\r\n")
					rw.Flush()
				} else {
					say("250-fake\r\n250 STARTTLS")
				}
			case up == "STARTTLS":
				say("220 go ahead")
				tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{tlsCert}})
				if err := tc.Handshake(); err != nil {
					return
				}
				conn = tc
				mk(tc)
				tlsOn = true
			case strings.HasPrefix(up, "AUTH PLAIN"):
				raw, _ := base64.StdEncoding.DecodeString(strings.Fields(l)[2])
				cp.auth = "PLAIN:" + strings.ReplaceAll(string(raw), "\x00", "|")
				say("235 ok")
			case up == "AUTH LOGIN":
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				u, _ := base64.StdEncoding.DecodeString(line())
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				p, _ := base64.StdEncoding.DecodeString(line())
				cp.auth = fmt.Sprintf("LOGIN:%s:%s", u, p)
				say("235 ok")
			case strings.HasPrefix(up, "MAIL FROM:"):
				cp.from = l[len("MAIL FROM:"):]
				say("250 ok")
			case strings.HasPrefix(up, "RCPT TO:"):
				cp.rcpt = append(cp.rcpt, l[len("RCPT TO:"):])
				say("250 ok")
			case up == "DATA":
				say("354 go")
				var sb strings.Builder
				for {
					d := line()
					if d == "." {
						break
					}
					sb.WriteString(d + "\n")
				}
				cp.data = sb.String()
				say("250 queued")
			case up == "QUIT":
				say("221 bye")
				got <- cp
				return
			default:
				say("502 unsupported")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, got, cert
}

func trust(t *testing.T, cert *x509.Certificate) {
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	smtpTLSConfigHook = func(c *tls.Config) { c.RootCAs = pool }
	t.Cleanup(func() { smtpTLSConfigHook = nil })
}

func TestEmailAuthMechanisms(t *testing.T) {
	for _, tc := range []struct{ mechs, wantAuth string }{
		{"LOGIN PLAIN", "PLAIN:|bob|s3cret"},
		{"LOGIN XOAUTH2", "LOGIN:bob:s3cret"},
	} {
		t.Run(tc.mechs, func(t *testing.T) {
			port, got, cert := fakeSMTP(t, tc.mechs)
			trust(t, cert)
			t.Setenv("TEST_SMTP_PW", "s3cret")
			cfg := config.EmailConfig{SMTPHost: "localhost", SMTPPort: port, SMTPUser: "bob", SMTPPasswordEnv: "TEST_SMTP_PW",
				To: []string{"a@x.org", "Bee <b@x.org>"}, FromAddress: "jfrog@x.org"}
			if err := SendEmail(cfg, "Transfer done", "line1\nline2"); err != nil {
				t.Fatal(err)
			}
			cp := <-got
			if cp.auth != tc.wantAuth {
				t.Errorf("auth = %q", cp.auth)
			}
			if !strings.HasPrefix(cp.from, "<jfrog@x.org>") || len(cp.rcpt) != 2 || cp.rcpt[1] != "<b@x.org>" {
				t.Errorf("envelope: %+v", cp)
			}
			for _, want := range []string{"Subject: Transfer done\n", "From: jfrog@x.org\n", "To: a@x.org, Bee <b@x.org>\n", "\nline1\nline2\n"} {
				if !strings.Contains(cp.data, want) {
					t.Errorf("data missing %q:\n%s", want, cp.data)
				}
			}
		})
	}
}

func TestEmailRejectsUntrustedCert(t *testing.T) {
	port, _, _ := fakeSMTP(t, "PLAIN")
	t.Setenv("TEST_SMTP_PW", "x")
	cfg := config.EmailConfig{SMTPHost: "localhost", SMTPPort: port, SMTPUser: "u", SMTPPasswordEnv: "TEST_SMTP_PW", To: []string{"a@x"}, FromAddress: "f@x"}
	if err := SendEmail(cfg, "s", "b"); err == nil {
		t.Fatal("expected certificate verification failure")
	}
}
