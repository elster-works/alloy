package auth

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// sessionRow reads sessionColumns and UserColumns on every authenticated
// request. Decoding the known wire layout directly avoids planning a pgx
// scan for each column. Unexpected types, formats, NULLs or timestamps fall
// back to the ordinary scan, preserving pgx's values and errors.
type sessionRow struct{ data *SessionData }

func (row sessionRow) targets() []any {
	return slices.Concat(sessionScanTargets(&row.data.Session), UserScanTargets(&row.data.User))
}

// ScanRow implements pgx.RowScanner.
func (row sessionRow) ScanRow(rows pgx.Rows) error {
	if row.decode(rows) {
		return nil
	}
	*row.data = SessionData{}
	return rows.Scan(row.targets()...)
}

// Each read consumes the next column and checks its wire type. A mismatch
// sends the entire row through pgx, using the ordinary scan destinations.
func (row sessionRow) decode(rows pgx.Rows) bool {
	r := sessionReader{fields: rows.FieldDescriptions(), values: rows.RawValues()}
	if len(r.fields) != len(r.values) {
		return false
	}
	// Keep the row's three UUIDs and all text under one allocation.
	size := 3 * 36
	for i, f := range r.fields {
		if f.DataTypeOID == pgtype.TextOID {
			size += len(r.values[i])
		}
	}
	r.arena.Grow(size)
	ss, u := &row.data.Session, &row.data.User
	ss.ID = r.uuid()
	ss.UserID = r.uuid()
	ss.ExpiresAt = r.timestamp()
	ss.IPAddress = r.textPtr()
	ss.UserAgent = r.textPtr()
	ss.CreatedAt = r.timestamp()
	ss.UpdatedAt = r.timestamp()
	ss.LastSeenAt = r.timestamp()
	ss.ClientKind = r.text()
	ss.Scope = r.text()
	ss.DeviceName = r.textPtr()

	u.ID = r.uuid()
	u.Username = r.text()
	u.DisplayName = r.textPtr()
	u.Image = r.textPtr()
	u.Banner = r.textPtr()
	u.Role = r.text()
	u.Status = r.text()
	u.DisabledAt = r.timestampPtr()
	u.AdminSuspendedAt = r.timestampPtr()
	if quota := r.next(pgtype.Int8OID, pgx.BinaryFormatCode); quota != nil {
		if len(quota) != 8 {
			return false
		}
		u.StorageQuotaBytes = new(int64(binary.BigEndian.Uint64(quota)))
	} else {
		u.StorageQuotaBytes = nil
	}
	enabled := r.next(pgtype.BoolOID, pgx.BinaryFormatCode)
	if len(enabled) != 1 {
		return false
	}
	u.ClipAnnouncementsEnabled = enabled[0] == 1
	u.ThemePreferences = bytes.Clone(r.next(pgtype.JSONBOID, pgx.TextFormatCode))
	u.CreatedAt = r.timestamp()
	u.UpdatedAt = r.timestamp()
	return !r.failed && r.col == len(r.fields)
}

type sessionReader struct {
	arena  strings.Builder
	fields []pgconn.FieldDescription
	values [][]byte
	col    int
	failed bool
}

func (r *sessionReader) next(oid uint32, format int16) []byte {
	i := r.col
	if i >= len(r.fields) || r.fields[i].DataTypeOID != oid || r.fields[i].Format != format {
		r.failed = true
		return nil
	}
	r.col++
	return r.values[i]
}

func (r *sessionReader) uuid() string {
	value := r.next(pgtype.UUIDOID, pgx.BinaryFormatCode)
	if len(value) != 16 {
		r.failed = true
		return ""
	}
	buf := httpx.FormatUUID([16]byte(value))
	return db.CopyString(&r.arena, buf[:])
}

func (r *sessionReader) text() string {
	v := r.next(pgtype.TextOID, pgx.TextFormatCode)
	if v == nil {
		r.failed = true
	}
	return db.CopyString(&r.arena, v)
}

func (r *sessionReader) textPtr() *string {
	v := r.next(pgtype.TextOID, pgx.TextFormatCode)
	if v == nil {
		return nil
	}
	return new(db.CopyString(&r.arena, v))
}

func (r *sessionReader) timestamp() time.Time {
	return r.timeOf(r.next(pgtype.TimestamptzOID, pgx.BinaryFormatCode))
}

func (r *sessionReader) timestampPtr() *time.Time {
	v := r.next(pgtype.TimestamptzOID, pgx.BinaryFormatCode)
	if v == nil {
		return nil
	}
	return new(r.timeOf(v))
}

func (r *sessionReader) timeOf(src []byte) time.Time {
	if len(src) != 8 {
		r.failed = true
		return time.Time{}
	}
	micros := int64(binary.BigEndian.Uint64(src))
	t := db.Timestamp(micros)
	if year := t.Year(); year < 1 || year > 9999 {
		r.failed = true
	}
	return t
}
