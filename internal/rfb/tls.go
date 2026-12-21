package rfb

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/bangsmackpow/govnc/internal/relayuri"
)

// CertificateInfo describes the peer certificate presented during VeNCrypt.
type CertificateInfo struct {
	Host              string
	Subject           string
	Issuer            string
	FingerprintSHA256 string
	NotBefore         string
	NotAfter          string
	SystemTrusted     bool
	PolicyErrors      string
}

// CertificatePrompt may accept an otherwise untrusted certificate. It runs only
// when no explicit --tls-fingerprint pin was supplied.
type CertificatePrompt func(info CertificateInfo) bool

// GenerateEphemeralCertificate creates a fresh RSA self-signed TLS certificate
// for one remote session and returns its certificates and lowercase SHA-256
// fingerprint of the DER certificate (the value the viewer pins).
func GenerateEphemeralCertificate() (tls.Certificate, string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("generate TLS key: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("generate TLS serial: %w", err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "OpenRMM Remote Session"},
		NotBefore:    now.Add(-5 * time.Minute),
		NotAfter:     now.Add(12 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"OpenRMM Remote Session"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create TLS certificate: %w", err)
	}
	sum := sha256.Sum256(der)
	fingerprint := hex.EncodeToString(sum[:])
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
		Leaf:        template,
	}, fingerprint, nil
}

func serverTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
}

func clientTLSConfig(host, pinnedFingerprint string, prompt CertificatePrompt) (*tls.Config, error) {
	pin := relayuri.NormalizeFingerprint(pinnedFingerprint)
	if pin != "" && !relayuri.IsFingerprint(pin) {
		return nil, errors.New("the --tls-fingerprint value is not a SHA-256 fingerprint (64 hex digits expected)")
	}
	config := &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //#nosec G402 -- certificate trust/pinning is verified in VerifyConnection below.
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("the server did not present a TLS certificate")
			}
			cert := state.PeerCertificates[0]
			sum := sha256.Sum256(cert.Raw)
			hash := hex.EncodeToString(sum[:])
			if pin != "" {
				if hash != pin {
					return fmt.Errorf(
						"TLS certificate fingerprint mismatch. Expected %s but the server presented %s",
						pin, hash,
					)
				}
				return nil
			}
			// Without a pin, system trust is preferred, then an interactive prompt.
			systemTrusted := verifySystemCertificate(state.PeerCertificates, host) == nil
			if systemTrusted {
				return nil
			}
			info := CertificateInfo{
				Host:              host,
				Subject:           cert.Subject.String(),
				Issuer:            cert.Issuer.String(),
				FingerprintSHA256: strings.ToUpper(hash),
				NotBefore:         cert.NotBefore.UTC().Format("2006-01-02 15:04"),
				NotAfter:          cert.NotAfter.UTC().Format("2006-01-02 15:04"),
				SystemTrusted:     false,
				PolicyErrors:      "certificate chain is not trusted or hostname does not match",
			}
			if prompt != nil && prompt(info) {
				return nil
			}
			return fmt.Errorf(
				"TLS certificate is not trusted (%s). SHA-256 fingerprint: %s. Supply --tls-fingerprint to trust it, or run interactively to confirm it",
				info.PolicyErrors, formatFingerprint(hash),
			)
		},
	}
	return config, nil
}

func verifySystemCertificate(certs []*x509.Certificate, host string) error {
	if len(certs) == 0 {
		return errors.New("no peer certificate")
	}
	intermediates := x509.NewCertPool()
	for _, cert := range certs[1:] {
		intermediates.AddCert(cert)
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return err
	}
	_, err = certs[0].Verify(x509.VerifyOptions{
		DNSName:       host,
		Roots:         roots,
		Intermediates: intermediates,
	})
	return err
}

// CertificateInfoFor builds displayable certificate details and the lowercase
// SHA-256 fingerprint of the leaf DER certificate.
func CertificateInfoFor(certs []*x509.Certificate, host string) (CertificateInfo, error) {
	if len(certs) == 0 {
		return CertificateInfo{}, errors.New("the server did not present a TLS certificate")
	}
	cert := certs[0]
	sum := sha256.Sum256(cert.Raw)
	hash := hex.EncodeToString(sum[:])
	trusted := verifySystemCertificate(certs, host) == nil
	policy := ""
	if !trusted {
		policy = "certificate chain is not trusted or hostname does not match"
	}
	return CertificateInfo{
		Host:              host,
		Subject:           cert.Subject.String(),
		Issuer:            cert.Issuer.String(),
		FingerprintSHA256: hash,
		NotBefore:         cert.NotBefore.UTC().Format("2006-01-02 15:04"),
		NotAfter:          cert.NotAfter.UTC().Format("2006-01-02 15:04"),
		SystemTrusted:     trusted,
		PolicyErrors:      policy,
	}, nil
}

func formatFingerprint(hash string) string {
	var builder strings.Builder
	for i := 0; i < len(hash); i += 2 {
		if i > 0 {
			builder.WriteByte(':')
		}
		end := i + 2
		if end > len(hash) {
			end = len(hash)
		}
		builder.WriteString(strings.ToUpper(hash[i:end]))
	}
	return builder.String()
}
