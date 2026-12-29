package attest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
)

// testSigstore issues bundles like the ones of actions/attest. The virtual
// Sigstore of sigstore-go cannot add GitHub's certificate extensions.
type testSigstore struct {
	t                                  *testing.T
	rootDER, intermediateDER           []byte
	intermediate                       *x509.Certificate
	caKey, certificateLogKey, rekorKey *ecdsa.PrivateKey
	since                              string
}

// claims are the parts of a signing request that the policy looks at.
type claims struct {
	issuer, workflow, workflowSHA, runner string
	repository, repositoryID              string
	predicate                             string
	subjects                              []string
	noLogEntry, noCertificateLog          bool
}

func goodClaims(subjects ...string) claims {
	return claims{
		issuer: issuer, workflow: signerWorkflow + "@refs/tags/v1.2.3", runner: githubHosted,
		workflowSHA: "0123456789abcdef0123456789abcdef01234567",
		repository:  "https://github.com/Acme/Game-Mod", repositoryID: "804070735",
		predicate: predicateType, subjects: subjects,
	}
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newTestSigstore(t *testing.T, name string) *testSigstore {
	t.Helper()
	s := &testSigstore{t: t, caKey: newKey(t), certificateLogKey: newKey(t), rekorKey: newKey(t),
		since: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}
	rootKey := newKey(t)
	template := func(cn string) *x509.Certificate {
		return &x509.Certificate{
			SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn, Organization: []string{name}},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
		}
	}
	rootTemplate := template("root")
	s.rootDER = s.certificate(rootTemplate, rootTemplate, rootKey, rootKey)
	parent, err := x509.ParseCertificate(s.rootDER)
	if err != nil {
		t.Fatal(err)
	}
	s.intermediateDER = s.certificate(template("intermediate"), parent, s.caKey, rootKey)
	if s.intermediate, err = x509.ParseCertificate(s.intermediateDER); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *testSigstore) certificate(template, parent *x509.Certificate, subject, signer *ecdsa.PrivateKey) []byte {
	s.t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &subject.PublicKey, signer)
	if err != nil {
		s.t.Fatal(err)
	}
	return der
}

func (s *testSigstore) sign(key *ecdsa.PrivateKey, message []byte) []byte {
	s.t.Helper()
	sum := sha256.Sum256(message)
	signature, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		s.t.Fatal(err)
	}
	return signature
}

func (s *testSigstore) public(key *ecdsa.PrivateKey) (der []byte, id [32]byte) {
	s.t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		s.t.Fatal(err)
	}
	return der, sha256.Sum256(der)
}

func (s *testSigstore) json(value any) []byte {
	s.t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		s.t.Fatal(err)
	}
	return data
}

// trustedRoot is the trusted_root.json that knows this instance.
func (s *testSigstore) trustedRoot() []byte { return s.json(s.trustedRootObject()) }

func (s *testSigstore) trustedRootObject() map[string]any {
	validity := map[string]any{"start": s.since}
	log := func(key *ecdsa.PrivateKey, address string) map[string]any {
		der, id := s.public(key)
		return map[string]any{
			"baseUrl": address, "hashAlgorithm": "SHA2_256", "logId": map[string]any{"keyId": id[:]},
			"publicKey": map[string]any{"rawBytes": der, "keyDetails": "PKIX_ECDSA_P256_SHA_256", "validFor": validity},
		}
	}
	return map[string]any{
		"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1",
		"tlogs":     []any{log(s.rekorKey, "https://rekor.test")},
		"ctlogs":    []any{log(s.certificateLogKey, "https://ctfe.test")},
		"certificateAuthorities": []any{map[string]any{
			"uri": "https://fulcio.test", "validFor": validity,
			"certChain": map[string]any{"certificates": []any{
				map[string]any{"rawBytes": s.intermediateDER}, map[string]any{"rawBytes": s.rootDER},
			}},
		}},
	}
}

// leaf issues a certificate with the Fulcio extensions of a GitHub workflow and
// the signed timestamp of the certificate log.
func (s *testSigstore) leaf(c claims, key *ecdsa.PrivateKey) []byte {
	s.t.Helper()
	san, err := url.Parse(c.workflow)
	if err != nil {
		s.t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), URIs: []*url.URL{san},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(9 * time.Minute),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	for _, extension := range []struct {
		id    asn1.ObjectIdentifier
		value string
	}{
		{certificate.OIDIssuerV2, c.issuer},
		{certificate.OIDBuildSignerURI, c.workflow},
		{certificate.OIDBuildSignerDigest, c.workflowSHA},
		{certificate.OIDRunnerEnvironment, c.runner},
		{certificate.OIDSourceRepositoryURI, c.repository},
		{certificate.OIDSourceRepositoryIdentifier, c.repositoryID},
	} {
		value, err := asn1.MarshalWithParams(extension.value, "utf8")
		if err != nil {
			s.t.Fatal(err)
		}
		template.ExtraExtensions = append(template.ExtraExtensions, pkix.Extension{Id: extension.id, Value: value})
	}
	der := s.certificate(template, s.intermediate, key, s.caKey)
	if c.noCertificateLog {
		return der
	}
	precertificate, err := x509.ParseCertificate(der)
	if err != nil {
		s.t.Fatal(err)
	}
	// RFC 6962, sections 3.2 and 3.3.
	stamp := binary.BigEndian.AppendUint64(nil, uint64(time.Now().UnixMilli()))
	issuerDER, _ := s.public(s.caKey)
	issuerHash := sha256.Sum256(issuerDER)
	tbs := precertificate.RawTBSCertificate
	signed := bytes.Join([][]byte{{0, 0}, stamp, {0, 1}, issuerHash[:],
		{byte(len(tbs) >> 16), byte(len(tbs) >> 8), byte(len(tbs))}, tbs, {0, 0}}, nil)
	signature := s.sign(s.certificateLogKey, signed)
	_, logID := s.public(s.certificateLogKey)
	entry := bytes.Join([][]byte{{0}, logID[:], stamp, {0, 0, 4, 3}, sized(signature)}, nil)
	list, err := asn1.Marshal(sized(sized(entry)))
	if err != nil {
		s.t.Fatal(err)
	}
	template.ExtraExtensions = append(template.ExtraExtensions, pkix.Extension{Id: sctExtension, Value: list})
	return s.certificate(template, s.intermediate, key, s.caKey)
}

func sized(data []byte) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...)
}

// attest returns a bundle in the format of actions/attest for a public
// repository: v0.3 with an entry of the first Rekor version.
func (s *testSigstore) attest(c claims) []byte {
	s.t.Helper()
	var subjects []any
	for i, digest := range c.subjects {
		subjects = append(subjects, map[string]any{"name": fmt.Sprintf("file-%d", i), "digest": map[string]any{"sha256": digest}})
	}
	payload := s.json(map[string]any{
		"_type": "https://in-toto.io/Statement/v1", "subject": subjects,
		"predicateType": c.predicate, "predicate": map[string]any{},
	})
	const payloadType = "application/vnd.in-toto+json"
	key := newKey(s.t)
	leaf := s.leaf(c, key)
	signature := s.sign(key, fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload))
	material := map[string]any{"certificate": map[string]any{"rawBytes": leaf}}
	if !c.noLogEntry {
		material["tlogEntries"] = []any{s.logEntry(payload, signature, leaf)}
	}
	return s.json(map[string]any{
		"mediaType":            "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": material,
		"dsseEnvelope": map[string]any{
			"payload": payload, "payloadType": payloadType, "signatures": []any{map[string]any{"sig": signature}},
		},
	})
}

func (s *testSigstore) logEntry(payload, signature, leaf []byte) map[string]any {
	hash := func(data []byte) map[string]any {
		return map[string]any{"algorithm": "sha256", "value": sha256Hex(data)}
	}
	body := s.json(map[string]any{"apiVersion": "0.0.1", "kind": "dsse", "spec": map[string]any{
		"envelopeHash": hash(append([]byte("envelope"), payload...)), "payloadHash": hash(payload),
		"signatures": []any{map[string]any{
			"signature": base64.StdEncoding.EncodeToString(signature),
			"verifier":  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf}),
		}},
	}})
	now := time.Now().Unix()
	_, id := s.public(s.rekorKey)
	promise := s.sign(s.rekorKey, s.json(map[string]any{
		"body": body, "integratedTime": now, "logID": hex.EncodeToString(id[:]), "logIndex": 0,
	}))
	leafHash := sha256.Sum256(append([]byte{0}, body...))
	const origin = "rekor.test - 1"
	note := fmt.Sprintf("%s\n1\n%s\n", origin, base64.StdEncoding.EncodeToString(leafHash[:]))
	checkpoint := fmt.Sprintf("%s\n\u2014 rekor.test %s\n", note,
		base64.StdEncoding.EncodeToString(append(id[:4:4], s.sign(s.rekorKey, []byte(note))...)))
	return map[string]any{
		"logIndex": "0", "logId": map[string]any{"keyId": id[:]}, "integratedTime": fmt.Sprint(now),
		"kindVersion":      map[string]any{"kind": "dsse", "version": "0.0.1"},
		"inclusionPromise": map[string]any{"signedEntryTimestamp": promise},
		"inclusionProof": map[string]any{
			"logIndex": "0", "treeSize": "1", "rootHash": leafHash[:], "hashes": []any{},
			"checkpoint": map[string]any{"envelope": checkpoint},
		},
		"canonicalizedBody": body,
	}
}
