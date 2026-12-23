package authn

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"

	"github.com/avalokhq/avalok/internal/model"
)

const (
	redirectBinding = saml.HTTPRedirectBinding
	rsaSHA256       = "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	spKeySetting    = "saml.sp_keypair"
)

// Attribute names tried when a provider doesn't configure one (Entra ID, ADFS, Okta, Google,
// Keycloak and LDAP-style OIDs).
var (
	defaultEmailAttrs = []string{"email", "mail", "emailAddress", "Email",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "urn:oid:0.9.2342.19200300.100.1.3"}
	defaultNameAttrs = []string{"displayName", "name", "cn",
		"http://schemas.microsoft.com/identity/claims/displayname", "urn:oid:2.16.840.1.113730.3.1.241"}
	defaultGroupAttrs = []string{"groups", "memberOf", "Group", "group",
		"http://schemas.microsoft.com/ws/2008/06/identity/claims/groups", "http://schemas.xmlsoap.org/claims/Group",
		"urn:oid:1.3.6.1.4.1.5923.1.5.1.1"}
)

type samlProvider struct {
	sp         *saml.ServiceProvider
	emailAttr  string
	nameAttr   string
	groupsAttr string
	// trustEmail: SAML has no email_verified; emails link accounts only when the admin vouches
	// that users can't change them at this IdP.
	trustEmail bool
}

type spKeypair struct {
	Cert string `json:"cert"` // PEM
	Key  string `json:"key"`  // encrypted PEM
}

// spCredentials returns the SP signing key: the provider's own when configured, otherwise
// one install-wide keypair generated on first use and stored (encrypted) in settings.
func (s *Service) spCredentials(ctx context.Context, ap *model.AuthProvider) (crypto.Signer, *x509.Certificate, error) {
	if c, k := ap.Secret["sp_certificate"], ap.Secret["sp_private_key"]; c != "" && k != "" {
		return parseKeypair([]byte(c), []byte(k))
	}
	var kp spKeypair
	found, err := s.st.GetSetting(ctx, spKeySetting, &kp)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		certPEM, keyPEM, err := generateKeypair()
		if err != nil {
			return nil, nil, err
		}
		enc, err := s.box.Encrypt(keyPEM, []byte("setting:"+spKeySetting))
		if err != nil {
			return nil, nil, err
		}
		// Another replica may win the race; always read back what was stored.
		if _, err := s.st.PutSettingIfAbsent(ctx, spKeySetting, spKeypair{Cert: string(certPEM), Key: enc}); err != nil {
			return nil, nil, err
		}
		if _, err := s.st.GetSetting(ctx, spKeySetting, &kp); err != nil {
			return nil, nil, err
		}
	}
	keyPEM, err := s.box.Decrypt(kp.Key, []byte("setting:"+spKeySetting))
	if err != nil {
		return nil, nil, fmt.Errorf("SAML SP key unreadable (was the KEK changed?): %w", err)
	}
	return parseKeypair([]byte(kp.Cert), keyPEM)
}

// baseSP builds the service provider without IdP metadata (enough to publish SP metadata).
func (s *Service) baseSP(ctx context.Context, ap *model.AuthProvider) (*saml.ServiceProvider, error) {
	if s.publicURL == nil {
		return nil, errors.New("AVALOK_PUBLIC_URL is not set")
	}
	key, cert, err := s.spCredentials(ctx, ap)
	if err != nil {
		return nil, err
	}
	md, acs := s.callbackURL(ap.ID, "metadata"), s.callbackURL(ap.ID, "acs")
	sp := &saml.ServiceProvider{
		EntityID:    orDefault(cfgString(ap.Config, "entity_id"), md.String()),
		Key:         key,
		Certificate: cert,
		MetadataURL: md,
		AcsURL:      acs,
		HTTPClient:  s.http,
	}
	if cfgBool(ap.Config, "sign_requests") {
		sp.SignatureMethod = rsaSHA256
	}
	return sp, nil
}

func (s *Service) buildSAML(ctx context.Context, ap *model.AuthProvider) (*samlProvider, error) {
	sp, err := s.baseSP(ctx, ap)
	if err != nil {
		return nil, err
	}
	switch mdURL, mdXML := cfgString(ap.Config, "metadata_url"), cfgString(ap.Config, "metadata_xml"); {
	case mdXML != "":
		sp.IDPMetadata, err = samlsp.ParseMetadata([]byte(mdXML))
	case mdURL != "":
		var u *url.URL
		if u, err = url.Parse(mdURL); err == nil {
			fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			sp.IDPMetadata, err = samlsp.FetchMetadata(fctx, s.http, *u)
			cancel()
		}
	default:
		err = errors.New("metadata_url or metadata_xml is required")
	}
	if err != nil {
		return nil, fmt.Errorf("IdP metadata: %w", err)
	}
	if sp.GetSSOBindingLocation(redirectBinding) == "" {
		return nil, errors.New("the IdP metadata has no HTTP-Redirect single sign-on endpoint")
	}
	return &samlProvider{sp: sp, emailAttr: cfgString(ap.Config, "email_attribute"),
		nameAttr: cfgString(ap.Config, "name_attribute"), groupsAttr: cfgString(ap.Config, "groups_attribute"),
		trustEmail: cfgBool(ap.Config, "trust_email")}, nil
}

// begin returns the IdP redirect URL. The request ID is kept to check InResponseTo.
func (p *samlProvider) begin(state string, data map[string]string) (string, error) {
	req, err := p.sp.MakeAuthenticationRequest(p.sp.GetSSOBindingLocation(redirectBinding), redirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", err
	}
	u, err := req.Redirect(state, p.sp)
	if err != nil {
		return "", err
	}
	data["request_id"] = req.ID
	return u.String(), nil
}

func (p *samlProvider) finish(r *http.Request, data map[string]string) (*identity, error) {
	a, err := p.sp.ParseResponse(r, []string{data["request_id"]})
	if err != nil {
		var ire *saml.InvalidResponseError
		if errors.As(err, &ire) && ire.PrivateErr != nil {
			err = ire.PrivateErr
		}
		return nil, ssoFail("sso_failed", "the SAML response could not be verified", err)
	}
	attrs := map[string][]string{}
	for _, st := range a.AttributeStatements {
		for _, at := range st.Attributes {
			vals := []string{}
			for _, v := range at.Values {
				if v.Value != "" {
					vals = append(vals, strings.TrimSpace(v.Value))
				}
			}
			attrs[at.Name] = append(attrs[at.Name], vals...)
			if at.FriendlyName != "" && at.FriendlyName != at.Name {
				attrs[at.FriendlyName] = append(attrs[at.FriendlyName], vals...)
			}
		}
	}
	id := &identity{
		Email:  firstAttr(attrs, p.emailAttr, defaultEmailAttrs),
		Name:   firstAttr(attrs, p.nameAttr, defaultNameAttrs),
		Groups: allAttr(attrs, p.groupsAttr, defaultGroupAttrs),
	}
	if a.Subject != nil && a.Subject.NameID != nil {
		id.Subject = a.Subject.NameID.Value
		if id.Email == "" && strings.Contains(id.Subject, "@") {
			id.Email = id.Subject
		}
	}
	id.EmailVerified = id.Email != "" && p.trustEmail
	if id.Name == "" {
		id.Name = id.Email
	}
	return id, nil
}

func spMetadata(sp *saml.ServiceProvider) ([]byte, error) {
	b, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

func firstAttr(attrs map[string][]string, configured string, defaults []string) string {
	if v := allAttr(attrs, configured, defaults); len(v) > 0 {
		return v[0]
	}
	return ""
}

func allAttr(attrs map[string][]string, configured string, defaults []string) []string {
	if configured != "" {
		if v := attrs[configured]; v != nil {
			return v
		}
		return []string{}
	}
	for _, k := range defaults {
		if v := attrs[k]; len(v) > 0 {
			return v
		}
	}
	return []string{}
}

func generateKeypair() (certPEM, keyPEM []byte, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Avalok SAML service provider"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

func parseKeypair(certPEM, keyPEM []byte) (crypto.Signer, *x509.Certificate, error) {
	cb, _ := pem.Decode(certPEM)
	if cb == nil {
		return nil, nil, errors.New("SP certificate is not PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("SP certificate: %w", err)
	}
	kb, _ := pem.Decode(keyPEM)
	if kb == nil {
		return nil, nil, errors.New("SP private key is not PEM")
	}
	var key any
	if key, err = x509.ParsePKCS8PrivateKey(kb.Bytes); err != nil {
		if key, err = x509.ParsePKCS1PrivateKey(kb.Bytes); err != nil {
			return nil, nil, fmt.Errorf("SP private key: %w", err)
		}
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, nil, errors.New("SP private key cannot sign")
	}
	return signer, cert, nil
}
