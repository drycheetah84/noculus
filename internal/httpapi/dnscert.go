package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"
)

// dnsCert keeps a certificate from Let's Encrypt for a name whose ports 80 and
// 443 aren't ours: the name is proved with a record in Cloudflare's DNS.
type dnsCert struct {
	host, dir, token string
	api              string // Cloudflare's
	have             atomic.Pointer[tls.Certificate]
}

func (c *dnsCert) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if t := c.have.Load(); t != nil {
		return t, nil
	}
	return nil, errors.New("no certificate yet")
}

// due is when to renew: after two thirds of the time that it is valid.
func due(t *tls.Certificate) time.Time {
	return t.Leaf.NotBefore.Add(t.Leaf.NotAfter.Sub(t.Leaf.NotBefore) * 2 / 3)
}

func (c *dnsCert) load() {
	t, err := tls.LoadX509KeyPair(filepath.Join(c.dir, c.host+".pem"), filepath.Join(c.dir, c.host+".key"))
	if err == nil && t.Leaf != nil && t.Leaf.VerifyHostname(c.host) == nil && time.Now().Before(t.Leaf.NotAfter) {
		c.have.Store(&t)
	}
}

// keep gets the certificate and renews it until ctx ends.
func (c *dnsCert) keep(ctx context.Context, say func(string, ...any)) {
	c.load()
	for {
		wait := time.Hour
		if t := c.have.Load(); t == nil || time.Now().After(due(t)) {
			ask, cancel := context.WithTimeout(ctx, 10*time.Minute)
			err := c.renew(ask)
			cancel()
			if err != nil && ctx.Err() == nil {
				say("no certificate for the gateway", "err", err)
				wait = 2 * time.Hour // there is a limit for failed tries
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (c *dnsCert) renew(ctx context.Context) error {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return err
	}
	account, err := ecKey(filepath.Join(c.dir, "account.key"))
	if err != nil {
		return err
	}
	ca := &acme.Client{Key: account, DirectoryURL: acme.LetsEncryptURL}
	if _, err := ca.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return err
	}
	order, err := ca.AuthorizeOrder(ctx, acme.DomainIDs(c.host))
	if err != nil {
		return err
	}
	for _, u := range order.AuthzURLs {
		z, err := ca.GetAuthorization(ctx, u)
		if err != nil {
			return err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		var ch *acme.Challenge
		for _, x := range z.Challenges {
			if x.Type == "dns-01" {
				ch = x
			}
		}
		if ch == nil {
			return errors.New("the authority doesn't offer a check by DNS")
		}
		text, err := ca.DNS01ChallengeRecord(ch.Token)
		if err != nil {
			return err
		}
		undo, err := c.record(ctx, "_acme-challenge."+c.host, text)
		if err != nil {
			return err
		}
		defer undo()
		select { // Cloudflare's servers need a moment
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(30 * time.Second):
		}
		if _, err := ca.Accept(ctx, ch); err != nil {
			return err
		}
		if _, err := ca.WaitAuthorization(ctx, u); err != nil {
			return err
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: c.host}, DNSNames: []string{c.host}}, key)
	if err != nil {
		return err
	}
	if order, err = ca.WaitOrder(ctx, order.URI); err != nil {
		return err
	}
	chain, _, err := ca.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return err
	}
	var cert bytes.Buffer
	for _, b := range chain {
		_ = pem.Encode(&cert, &pem.Block{Type: "CERTIFICATE", Bytes: b})
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	name := filepath.Join(c.dir, c.host)
	if err := os.WriteFile(name+".key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(name+".pem", cert.Bytes(), 0o600); err != nil {
		return err
	}
	c.load()
	if t := c.have.Load(); t == nil || time.Now().After(due(t)) {
		return errors.New("the new certificate can't be used")
	}
	return nil
}

func ecKey(path string) (*ecdsa.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		if p, _ := pem.Decode(b); p != nil {
			return x509.ParseECPrivateKey(p.Bytes)
		}
		return nil, errors.New("the account key is damaged")
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	b, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	return k, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b}), 0o600)
}

// record adds a text record and returns what takes it away again.
func (c *dnsCert) record(ctx context.Context, name, text string) (func(), error) {
	var zones []struct{ ID, Name string }
	labels := strings.Split(c.host, ".")
	zone := strings.Join(labels[max(0, len(labels)-2):], ".")
	if err := c.call(ctx, "GET", "/zones?name="+url.QueryEscape(zone), nil, &zones); err != nil {
		return nil, err
	}
	if len(zones) != 1 {
		return nil, fmt.Errorf("the Cloudflare key can't see %s", zone)
	}
	at := "/zones/" + zones[0].ID + "/dns_records"
	var made struct{ ID string }
	if err := c.call(ctx, "POST", at, map[string]any{"type": "TXT", "name": name, "content": `"` + text + `"`, "ttl": 60}, &made); err != nil {
		return nil, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = c.call(ctx, "DELETE", at+"/"+made.ID, nil, nil)
	}, nil
}

func (c *dnsCert) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.api+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var got struct {
		Success bool
		Errors  []struct {
			Code    int
			Message string
		}
		Result json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&got); err != nil {
		return fmt.Errorf("Cloudflare answered %s", res.Status)
	}
	if !got.Success {
		return fmt.Errorf("Cloudflare refused %s: %v", method, got.Errors)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(got.Result, out)
}
