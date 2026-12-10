package access

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"
)

const (
	ReportGrantLifetime = 10 * time.Minute
	reportGrantPayload  = sha256.Size + 8
	reportGrantBytes    = reportGrantPayload + sha256.Size
)

func signReportGrant(runID string, session Session, payload []byte) []byte {
	mac := hmac.New(sha256.New, session.reportKey[:])
	mac.Write([]byte(runID))
	mac.Write(payload)
	return mac.Sum(nil)
}

func (s *Sessions) ReportGrant(cookie, runID string, now time.Time) (string, bool) {
	sessionHash := sha256.Sum256([]byte(cookie))
	session, ok := s.lookupHash(sessionHash, now)
	if !ok {
		return "", false
	}
	var grant [reportGrantBytes]byte
	copy(grant[:sha256.Size], sessionHash[:])
	binary.BigEndian.PutUint64(grant[sha256.Size:reportGrantPayload], uint64(now.Add(ReportGrantLifetime).Unix()))
	copy(grant[reportGrantPayload:], signReportGrant(runID, session, grant[:reportGrantPayload]))
	return base64.RawURLEncoding.EncodeToString(grant[:]), true
}

func (s *Sessions) ReadReportGrant(value, runID string, now time.Time) (Session, [sha256.Size]byte, bool) {
	var hash [sha256.Size]byte
	if len(value) != base64.RawURLEncoding.EncodedLen(reportGrantBytes) {
		return Session{}, hash, false
	}
	grant, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(grant) != reportGrantBytes {
		return Session{}, hash, false
	}
	expiry := int64(binary.BigEndian.Uint64(grant[sha256.Size:reportGrantPayload]))
	if now.Unix() >= expiry {
		return Session{}, hash, false
	}
	copy(hash[:], grant[:sha256.Size])
	session, ok := s.lookupHash(hash, now)
	if !ok || !hmac.Equal(grant[reportGrantPayload:], signReportGrant(runID, session, grant[:reportGrantPayload])) {
		return Session{}, hash, false
	}
	return session, hash, true
}
