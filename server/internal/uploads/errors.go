package uploads

import (
	"strconv"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// StorageQuotaExceededDetails is error.details of 413 storage_quota_exceeded.
type StorageQuotaExceededDetails struct {
	UsedBytes  int64 `json:"usedBytes"`
	QuotaBytes int64 `json:"quotaBytes"`
}

func quotaExceeded(usedBytes, quotaBytes int64) *httpx.Error {
	return httpx.PayloadTooLarge("Storage quota exceeded").
		WithCode("storage_quota_exceeded").
		WithDetails(StorageQuotaExceededDetails{UsedBytes: usedBytes, QuotaBytes: quotaBytes})
}

// quotaCheck applies a user's quota to incoming bytes. reserved are bytes
// already counted in used that the incoming bytes replace. A nil quota is
// unlimited.
func quotaCheck(quotaBytes *int64, usedBytes, incomingBytes, reservedBytes int64) *httpx.Error {
	if quotaBytes != nil && storage.UploadWouldExceedQuota(*quotaBytes, usedBytes, incomingBytes, reservedBytes) {
		return quotaExceeded(usedBytes, *quotaBytes)
	}
	return nil
}

func clipBusy(message string) *httpx.Error {
	return httpx.Conflict(message).WithCode("clip_busy")
}

func clipSourceChanged() *httpx.Error {
	return httpx.Conflict("Screenshot changed. Reload before editing").WithCode("clip_source_changed")
}

func ticketClosed() *httpx.Error {
	return httpx.Gone("Upload ticket has expired or already been used")
}

func storageFull() *httpx.Error {
	return httpx.InsufficientStorage("The server is out of storage space")
}

func interrupted() *httpx.Error {
	return httpx.BadRequest("Upload was interrupted")
}

// mib formats a byte count in MiB the way JavaScript prints a number, for
// error messages.
func mib(bytes int64) string {
	return strconv.FormatFloat(float64(bytes)/1024/1024, 'f', -1, 64)
}
