// Package notify sends run notifications by e-mail (SMTP + STARTTLS) or by
// posting JSON to a webhook.
package notify

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ps-jfrog/automate_transfer_files_and_jpd_compare_report/jfrog-transfer-automation-go/internal/config"
)

// SMTP TLS verification.
//
// Python's smtplib.starttls() is called without a context and therefore uses
// ssl._create_stdlib_context(), which does NOT verify the server certificate.
// The Go port verifies the certificate and host name by default (stricter than
// Python). Relays with self-signed/mismatched certificates that worked with the
// Python tool can opt back in with JFROG_TRANSFER_SMTP_INSECURE_SKIP_VERIFY=1.
// Tests inject trust through smtpTLSConfigHook (unexported).
const insecureEnv = "JFROG_TRANSFER_SMTP_INSECURE_SKIP_VERIFY"

var smtpTLSConfigHook func(*tls.Config)

func smtpTLSConfig(host string) *tls.Config {
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	switch strings.ToLower(os.Getenv(insecureEnv)) {
	case "1", "true", "yes":
		cfg.InsecureSkipVerify = true
	}
	if smtpTLSConfigHook != nil {
		smtpTLSConfigHook(cfg)
	}
	return cfg
}

// loginAuth implements the (non-standard but widespread) AUTH LOGIN mechanism
// needed by e.g. Office 365. It is only ever used on a connection that has
// already been upgraded with STARTTLS.
type loginAuth struct{ user, pass string }

func (a *loginAuth) Start(*smtp.ServerInfo) (string, []byte, error) { return "LOGIN", nil, nil }
func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(fromServer))) {
	case "username:":
		return []byte(a.user), nil
	case "password:":
		return []byte(a.pass), nil
	}
	return nil, fmt.Errorf("unexpected AUTH LOGIN challenge %q", fromServer)
}

// chooseAuth picks PLAIN, then LOGIN, then CRAM-MD5 from the server's
// advertised mechanisms. smtp.PlainAuth is safe here: Client.StartTLS marks the
// connection as TLS (so localhost is not special-cased) and the host matches
// the name given to NewClient.
func chooseAuth(mechs, host, user, pass string) (smtp.Auth, error) {
	has := map[string]bool{}
	for _, m := range strings.Fields(strings.ToUpper(mechs)) {
		has[m] = true
	}
	switch {
	case has["PLAIN"]:
		return smtp.PlainAuth("", user, pass, host), nil
	case has["LOGIN"]:
		return &loginAuth{user, pass}, nil
	case has["CRAM-MD5"]:
		return smtp.CRAMMD5Auth(user, pass), nil
	}
	return nil, errors.New("SMTP AUTH extension not supported by server (no PLAIN, LOGIN or CRAM-MD5)")
}

func bareAddr(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		return a.Address
	}
	return s
}

func buildMessage(from string, to []string, subject, body string) []byte {
	var b bytes.Buffer
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	norm := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	ascii := true
	for i := 0; i < len(body); i++ {
		if body[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		b.WriteString("Content-Type: text/plain; charset=\"us-ascii\"\r\nContent-Transfer-Encoding: 7bit\r\n\r\n")
		b.WriteString(norm)
	} else {
		b.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		enc := base64.StdEncoding.EncodeToString([]byte(norm))
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc)
	}
	b.WriteString("\r\n")
	return b.Bytes()
}

// SendEmail sends a plain-text message using STARTTLS. The password is read
// from the environment variable named by cfg.SMTPPasswordEnv.
func SendEmail(cfg config.EmailConfig, subject, body string) error {
	password := os.Getenv(cfg.SMTPPasswordEnv)
	if cfg.SMTPHost == "" || cfg.SMTPUser == "" || password == "" {
		return errors.New("Email config is incomplete")
	}
	addr := net.JoinHostPort(cfg.SMTPHost, strconv.Itoa(cfg.SMTPPort))
	conn, err := (&net.Dialer{Timeout: 60 * time.Second}).Dial("tcp", addr)
	if err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, cfg.SMTPHost)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Hello("localhost"); err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return errors.New("STARTTLS extension not supported by server")
	}
	if err := c.StartTLS(smtpTLSConfig(cfg.SMTPHost)); err != nil {
		return err
	}
	_, mechs := c.Extension("AUTH")
	auth, err := chooseAuth(mechs, cfg.SMTPHost, cfg.SMTPUser, password)
	if err != nil {
		return err
	}
	if err := c.Auth(auth); err != nil {
		return err
	}
	if err := c.Mail(bareAddr(cfg.FromAddress)); err != nil {
		return err
	}
	for _, r := range cfg.To {
		if err := c.Rcpt(bareAddr(r)); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(buildMessage(cfg.FromAddress, cfg.To, subject, body)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// PostWebhook POSTs payload as JSON. Content-Type defaults to
// application/json unless headers set it; non-2xx responses are errors.
func PostWebhook(url string, payload map[string]any, headers map[string]string) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return err
	}
	body := bytes.TrimRight(buf.Bytes(), "\n")
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d for url: %s", resp.StatusCode, url)
	}
	return nil
}
