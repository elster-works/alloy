package auth

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// sessionRow decodes the session lookup's row (sessionColumns, then
// UserColumns) straight from the wire.
//
// The lookup runs on every authenticated request, and pgx plans a scan for
// each of its 24 columns on every query (about 30 allocations and a few
// percent of the request's CPU). The columns' types and formats are fixed, so
// this decodes them directly and produces the same values pgx would: strings
// copied out, nullable columns as nil or a fresh pointer, timestamps from
// time.Unix in time.Local like pgx's binary path, jsonb text copied into a
// fresh RawMessage.
//
// Anything it does not expect (another type or format, NULL in a NOT NULL
// column, a timestamp outside years 1-9999, infinity) falls back to pgx's own
// Scan, which then yields exactly pgx's result or error.
type sessionRow struct{ data *SessionData }

// sessionRowLayout is the type and wire format of each column, in order.
var sessionRowLayout = [...]struct {
	oid    uint32
	format int16
}{
	// auth_session
	{pgtype.UUIDOID, pgtype.BinaryFormatCode},        // id
	{pgtype.UUIDOID, pgtype.BinaryFormatCode},        // user_id
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // expires_at
	{pgtype.TextOID, pgtype.TextFormatCode},          // ip_address
	{pgtype.TextOID, pgtype.TextFormatCode},          // user_agent
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // created_at
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // updated_at
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // last_seen_at
	{pgtype.TextOID, pgtype.TextFormatCode},          // client_kind
	{pgtype.TextOID, pgtype.TextFormatCode},          // device_name
	// user
	{pgtype.UUIDOID, pgtype.BinaryFormatCode},        // id
	{pgtype.TextOID, pgtype.TextFormatCode},          // username
	{pgtype.TextOID, pgtype.TextFormatCode},          // display_name
	{pgtype.TextOID, pgtype.TextFormatCode},          // image
	{pgtype.TextOID, pgtype.TextFormatCode},          // banner
	{pgtype.TextOID, pgtype.TextFormatCode},          // role
	{pgtype.TextOID, pgtype.TextFormatCode},          // status
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // disabled_at
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // admin_suspended_at
	{pgtype.Int8OID, pgtype.BinaryFormatCode},        // storage_quota_bytes
	{pgtype.BoolOID, pgtype.BinaryFormatCode},        // clip_announcements_enabled
	{pgtype.JSONBOID, pgtype.TextFormatCode},         // theme_preferences
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // created_at
	{pgtype.TimestamptzOID, pgtype.BinaryFormatCode}, // updated_at
}

func (row sessionRow) targets() []any {
	ss, u := &row.data.Session, &row.data.User
	return []any{
		&ss.ID, &ss.UserID, &ss.ExpiresAt, &ss.IPAddress, &ss.UserAgent,
		&ss.CreatedAt, &ss.UpdatedAt, &ss.LastSeenAt, &ss.ClientKind, &ss.DeviceName,
		&u.ID, &u.Username, &u.DisplayName, &u.Image, &u.Banner, &u.Role, &u.Status,
		&u.DisabledAt, &u.AdminSuspendedAt, &u.StorageQuotaBytes, &u.ClipAnnouncementsEnabled,
		&u.ThemePreferences, &u.CreatedAt, &u.UpdatedAt,
	}
}

// ScanRow implements pgx.RowScanner.
func (row sessionRow) ScanRow(rows pgx.Rows) error {
	if !row.decode(rows) {
		*row.data = SessionData{}
		return rows.Scan(row.targets()...)
	}
	return nil
}

func (row sessionRow) decode(rows pgx.Rows) bool {
	fields := rows.FieldDescriptions()
	values := rows.RawValues()
	if len(fields) != len(sessionRowLayout) || len(values) != len(sessionRowLayout) {
		return false
	}
	for i, want := range sessionRowLayout {
		if fields[i].DataTypeOID != want.oid || fields[i].Format != want.format {
			return false
		}
	}
	ss, u := &row.data.Session, &row.data.User
	ok := decodeUUID(values[0], &ss.ID) &&
		decodeUUID(values[1], &ss.UserID) &&
		decodeTime(values[2], &ss.ExpiresAt) &&
		decodeNullText(values[3], &ss.IPAddress) &&
		decodeNullText(values[4], &ss.UserAgent) &&
		decodeTime(values[5], &ss.CreatedAt) &&
		decodeTime(values[6], &ss.UpdatedAt) &&
		decodeTime(values[7], &ss.LastSeenAt) &&
		decodeText(values[8], &ss.ClientKind) &&
		decodeNullText(values[9], &ss.DeviceName) &&
		decodeUUID(values[10], &u.ID) &&
		decodeText(values[11], &u.Username) &&
		decodeNullText(values[12], &u.DisplayName) &&
		decodeNullText(values[13], &u.Image) &&
		decodeNullText(values[14], &u.Banner) &&
		decodeText(values[15], &u.Role) &&
		decodeText(values[16], &u.Status) &&
		decodeNullTime(values[17], &u.DisabledAt) &&
		decodeNullTime(values[18], &u.AdminSuspendedAt) &&
		decodeNullInt8(values[19], &u.StorageQuotaBytes) &&
		decodeBool(values[20], &u.ClipAnnouncementsEnabled) &&
		decodeJSON(values[21], &u.ThemePreferences) &&
		decodeTime(values[22], &u.CreatedAt) &&
		decodeTime(values[23], &u.UpdatedAt)
	return ok
}

func decodeUUID(src []byte, dst *string) bool {
	if len(src) != 16 {
		return false
	}
	var buf [36]byte
	hex.Encode(buf[0:8], src[0:4])
	buf[8] = '-'
	hex.Encode(buf[9:13], src[4:6])
	buf[13] = '-'
	hex.Encode(buf[14:18], src[6:8])
	buf[18] = '-'
	hex.Encode(buf[19:23], src[8:10])
	buf[23] = '-'
	hex.Encode(buf[24:], src[10:16])
	*dst = string(buf[:])
	return true
}

func decodeText(src []byte, dst *string) bool {
	if src == nil {
		return false
	}
	*dst = string(src)
	return true
}

func decodeNullText(src []byte, dst **string) bool {
	if src == nil {
		*dst = nil
		return true
	}
	s := string(src)
	*dst = &s
	return true
}

// Microseconds from the Unix epoch to 2000-01-01, Postgres' timestamp epoch.
const unixToY2KMicros = 946_684_800 * 1_000_000

func decodeTime(src []byte, dst *time.Time) bool {
	if len(src) != 8 {
		return false
	}
	micros := int64(binary.BigEndian.Uint64(src))
	t := time.Unix(unixToY2KMicros/1_000_000+micros/1_000_000,
		unixToY2KMicros%1_000_000*1_000+micros%1_000_000*1_000)
	// Infinity and far-off years go through pgx, which rejects or bounds
	// them its own way.
	if year := t.Year(); year < 1 || year > 9999 {
		return false
	}
	*dst = t
	return true
}

func decodeNullTime(src []byte, dst **time.Time) bool {
	if src == nil {
		*dst = nil
		return true
	}
	var t time.Time
	if !decodeTime(src, &t) {
		return false
	}
	*dst = &t
	return true
}

func decodeNullInt8(src []byte, dst **int64) bool {
	if src == nil {
		*dst = nil
		return true
	}
	if len(src) != 8 {
		return false
	}
	n := int64(binary.BigEndian.Uint64(src))
	*dst = &n
	return true
}

func decodeBool(src []byte, dst *bool) bool {
	if len(src) != 1 {
		return false
	}
	*dst = src[0] == 1
	return true
}

func decodeJSON(src []byte, dst *json.RawMessage) bool {
	if src == nil {
		*dst = nil
		return true
	}
	*dst = make(json.RawMessage, len(src))
	copy(*dst, src)
	return true
}
