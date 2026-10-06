package desktopgrant

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DatabaseRevocations persists grant/device revocation across process restart.
type DatabaseRevocations struct{}

func (DatabaseRevocations) IsGrantRevoked(ctx context.Context, jti string, now time.Time) (bool, error) {
	if strings.TrimSpace(jti) == "" || model.DB == nil {
		return false, nil
	}
	var row model.DesktopAIGrantRevocation
	err := model.DB.WithContext(ctx).Where("jti = ? AND expires_at > ?", jti, now.Unix()).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (DatabaseRevocations) IsDeviceRevoked(ctx context.Context, deviceID string, now time.Time) (bool, error) {
	if strings.TrimSpace(deviceID) == "" || model.DB == nil {
		return false, nil
	}
	var row model.DesktopAIGrantRevocation
	err := model.DB.WithContext(ctx).
		Where("device_id = ? AND expires_at > ?", deviceID, now.Unix()).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (DatabaseRevocations) RevokeGrant(ctx context.Context, jti string, until time.Time, reason string) error {
	if strings.TrimSpace(jti) == "" || model.DB == nil {
		return ErrInvalidGrant
	}
	row := &model.DesktopAIGrantRevocation{JTI: jti, ExpiresAt: until.Unix(), Reason: trimReason(reason)}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.DesktopAIGrantRevocation
		err := tx.Where("jti = ?", jti).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(row).Error
		}
		if err != nil {
			return err
		}
		return tx.Model(&existing).Updates(map[string]any{"expires_at": row.ExpiresAt, "reason": row.Reason}).Error
	})
}

func (DatabaseRevocations) RevokeDevice(ctx context.Context, deviceID string, until time.Time, reason string) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" || model.DB == nil {
		return ErrDeviceMismatch
	}
	// Device revocations use a deterministic synthetic JTI so the unique index
	// remains valid while IsDeviceRevoked can still query the device column.
	row := &model.DesktopAIGrantRevocation{JTI: "device:" + deviceID, DeviceID: deviceID, ExpiresAt: until.Unix(), Reason: trimReason(reason)}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing model.DesktopAIGrantRevocation
		err := tx.Where("jti = ?", row.JTI).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(row).Error
		}
		if err != nil {
			return err
		}
		return tx.Model(&existing).Updates(map[string]any{"device_id": deviceID, "expires_at": row.ExpiresAt, "reason": row.Reason}).Error
	})
}

func trimReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if len(reason) > 240 {
		return reason[:240]
	}
	return reason
}

// DatabaseEntitlements resolves the existing NewAPI product entitlement. The
// local grant request never gets to choose a user or bypass this check.
type DatabaseEntitlements struct{}

func (DatabaseEntitlements) HasAIEntitlement(_ context.Context, userID, _ string) (bool, error) {
	id, err := strconv.Atoi(strings.TrimSpace(userID))
	if err != nil || id <= 0 {
		return false, ErrEntitlement
	}
	ok, err := model.HasActiveProductEntitlement(id, common.ProductKeyNovel)
	if err != nil {
		return false, err
	}
	return ok, nil
}

// DatabaseQuotaLedger uses the users row as the source of truth and stores a
// separate charge receipt for idempotency. The balance update and receipt
// insert happen in one database transaction.
type DatabaseQuotaLedger struct{}

// errChargeRace signals that a concurrent writer changed the charge row while
// this transaction was applying a reserve extension. The outer retry loop
// re-reads and takes the idempotent path.
var errChargeRace = errors.New("desktop ai charge race")

func validDesktopQuotaValue(value int64) bool {
	return value >= 0 && value <= int64(common.MaxQuota)
}

func validDesktopQuotaAmount(amount int64) bool {
	return amount > 0 && amount <= int64(common.MaxQuota)
}

func validateDesktopReservation(reservation QuotaReservation) error {
	operationID := strings.TrimSpace(reservation.OperationID)
	if operationID == "" || len(operationID) > MaxOperationIDSize || !validDesktopQuotaAmount(reservation.Units) {
		return ErrInvalidGrant
	}
	return nil
}

func validateDesktopCharge(charge *model.DesktopAICharge) error {
	if charge == nil || !validDesktopQuotaValue(charge.Reserved) || !validDesktopQuotaValue(charge.Actual) {
		return ErrInvalidGrant
	}
	if charge.Status != "reserved" && charge.Status != "settled" && charge.Status != "refunded" {
		return ErrInvalidGrant
	}
	if charge.Status != "reserved" && charge.Actual > charge.Reserved {
		return ErrInvalidGrant
	}
	return nil
}

func increaseDesktopUserQuotaTx(tx *gorm.DB, userID int, amount int64) error {
	if !validDesktopQuotaAmount(amount) {
		return ErrInvalidGrant
	}
	result := tx.Model(&model.User{}).
		Where("id = ? AND quota <= ?", userID, int64(common.MaxQuota)-amount).
		Update("quota", gorm.Expr("quota + ?", amount))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrQuotaExceeded
	}
	return nil
}

func ensureDesktopUserTx(tx *gorm.DB, userID int) error {
	var user model.User
	return lockChargeRow(tx).Where("id = ?", userID).First(&user).Error
}

func (DatabaseQuotaLedger) Reserve(ctx context.Context, userID, grantJTI, operationID string, units int64) (QuotaReservation, error) {
	return DatabaseQuotaLedger{}.ReserveWithIdentity(ctx, userID, grantJTI, operationID, "", "", "", units)
}

func (DatabaseQuotaLedger) ReserveWithIdentity(ctx context.Context, userID, grantJTI, operationID, deviceID, installationID, clientType string, units int64) (QuotaReservation, error) {
	operationID = strings.TrimSpace(operationID)
	id, err := strconv.Atoi(strings.TrimSpace(userID))
	if err != nil || id <= 0 || operationID == "" || !validDesktopQuotaAmount(units) || len(operationID) > MaxOperationIDSize || model.DB == nil {
		return QuotaReservation{}, ErrInvalidGrant
	}
	var result QuotaReservation
	// Unique-key races on first insert and CAS failures on ReserveAdditional are
	// retried so the loser re-reads the winner's row and takes the idempotent path
	// instead of surfacing an opaque 503.
	for attempt := 0; attempt < 4; attempt++ {
		result = QuotaReservation{UserID: userID, OperationID: operationID, DeviceID: deviceID, InstallationID: installationID, ClientType: clientType, Units: units}
		err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return reserveChargeTx(tx, id, grantJTI, operationID, deviceID, installationID, clientType, units, &result)
		})
		if err == nil {
			return result, nil
		}
		if errors.Is(err, ErrQuotaExceeded) || errors.Is(err, ErrIdempotencyConflict) || errors.Is(err, ErrInvalidGrant) {
			return QuotaReservation{}, err
		}
		if isUniqueConstraintError(err) || errors.Is(err, errChargeRace) {
			continue
		}
		return QuotaReservation{}, err
	}
	if isUniqueConstraintError(err) || errors.Is(err, errChargeRace) {
		// Final best-effort re-read outside the failed race path.
		result = QuotaReservation{UserID: userID, OperationID: operationID, DeviceID: deviceID, InstallationID: installationID, ClientType: clientType, Units: units}
		err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return reserveChargeTx(tx, id, grantJTI, operationID, deviceID, installationID, clientType, units, &result)
		})
		if err == nil {
			return result, nil
		}
	}
	if isUniqueConstraintError(err) {
		return QuotaReservation{}, ErrIdempotencyConflict
	}
	return QuotaReservation{}, err
}

func reserveChargeTx(tx *gorm.DB, userID int, grantJTI, operationID, deviceID, installationID, clientType string, units int64, result *QuotaReservation) error {
	if userID <= 0 || !validDesktopQuotaAmount(units) {
		return ErrInvalidGrant
	}
	var charge model.DesktopAICharge
	// Row lock serializes concurrent ReserveAdditional on the same charge for
	// MySQL/PostgreSQL. SQLite skips FOR UPDATE (single-writer) and relies on
	// CAS + unique-constraint retry instead.
	findErr := lockChargeRow(tx).Where("user_id = ? AND operation_id = ?", userID, operationID).First(&charge).Error
	if findErr == nil {
		return applyExistingCharge(tx, &charge, userID, grantJTI, deviceID, installationID, clientType, units, result)
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return findErr
	}
	updated := tx.Model(&model.User{}).
		Where("id = ? AND quota >= ? AND quota <= ?", userID, units, int64(common.MaxQuota)).
		Update("quota", gorm.Expr("quota - ?", units))
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return ErrQuotaExceeded
	}
	charge = model.DesktopAICharge{
		UserId: userID, GrantJTI: grantJTI, OperationID: operationID,
		DeviceID: deviceID, InstallationID: installationID, ClientType: clientType,
		Reserved: units, Status: "reserved",
	}
	created := tx.Create(&charge)
	if created.Error != nil {
		// Unique conflict: peer won the insert. Roll back this tx (quota
		// decrement included) and let the outer loop re-read.
		return created.Error
	}
	if created.RowsAffected != 1 {
		return errChargeRace
	}
	result.Units = units
	result.AlreadyDone = false
	return nil
}

func applyExistingCharge(tx *gorm.DB, charge *model.DesktopAICharge, userID int, grantJTI, deviceID, installationID, clientType string, units int64, result *QuotaReservation) error {
	if !validDesktopQuotaAmount(units) {
		return ErrInvalidGrant
	}
	if err := validateDesktopCharge(charge); err != nil {
		return err
	}
	if charge.GrantJTI != grantJTI {
		return ErrIdempotencyConflict
	}
	if (deviceID != "" && charge.DeviceID != deviceID) || (installationID != "" && charge.InstallationID != installationID) || (clientType != "" && charge.ClientType != clientType) {
		return ErrIdempotencyConflict
	}
	if deviceID != "" && charge.DeviceID == "" {
		updated := tx.Model(&model.DesktopAICharge{}).
			Where("id = ? AND device_id = ?", charge.Id, "").Updates(map[string]any{
			"device_id": deviceID, "installation_id": installationID, "client_type": clientType,
		})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return errChargeRace
		}
		charge.DeviceID = deviceID
		charge.InstallationID = installationID
		charge.ClientType = clientType
	}
	if charge.Status != "reserved" {
		// Settled/refunded with matching units is an idempotent AlreadyDone
		// success; conflicting units remain a hard conflict.
		if charge.Reserved == units {
			result.Units = charge.Reserved
			result.AlreadyDone = true
			return nil
		}
		return ErrIdempotencyConflict
	}
	switch {
	case charge.Reserved == units:
		// Active reservation reuse: success without double charge, and without
		// AlreadyDone so a later Settle can still flip status to settled.
		result.Units = charge.Reserved
		result.AlreadyDone = false
		return nil
	case units < charge.Reserved:
		return ErrIdempotencyConflict
	default:
		// Streaming/provider accounting can discover a larger target after the
		// initial reserve. Only the delta is deducted; CAS on reserved prevents
		// two concurrent extensions from both applying the same delta.
		increment := units - charge.Reserved
		updated := tx.Model(&model.User{}).
			Where("id = ? AND quota >= ? AND quota <= ?", userID, increment, int64(common.MaxQuota)).
			Update("quota", gorm.Expr("quota - ?", increment))
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrQuotaExceeded
		}
		cas := tx.Model(&model.DesktopAICharge{}).
			Where("id = ? AND reserved = ? AND status = ?", charge.Id, charge.Reserved, "reserved").
			Update("reserved", units)
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return errChargeRace
		}
		result.Units = units
		result.AlreadyDone = false
		return nil
	}
}

func (DatabaseQuotaLedger) Settle(ctx context.Context, reservation QuotaReservation, actualUnits int64) error {
	if err := validateDesktopReservation(reservation); err != nil {
		return err
	}
	if actualUnits < 0 || actualUnits > int64(common.MaxQuota) || actualUnits > reservation.Units || model.DB == nil {
		return ErrInvalidGrant
	}
	if reservation.AlreadyDone {
		return nil
	}
	id, err := strconv.Atoi(strings.TrimSpace(reservation.UserID))
	if err != nil || id <= 0 {
		return ErrInvalidGrant
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var charge model.DesktopAICharge
		if err := lockChargeRow(tx).Where("user_id = ? AND operation_id = ?", id, reservation.OperationID).First(&charge).Error; err != nil {
			return err
		}
		if err := validateDesktopCharge(&charge); err != nil {
			return err
		}
		if charge.Status != "reserved" {
			if charge.Reserved == reservation.Units && (charge.Status == "settled" || charge.Status == "refunded") {
				return nil
			}
			return errChargeRace
		}
		if charge.Reserved != reservation.Units {
			return errChargeRace
		}
		if actualUnits > charge.Reserved {
			return ErrInvalidGrant
		}
		refund := charge.Reserved - actualUnits
		if refund > 0 {
			if !validDesktopQuotaAmount(refund) {
				return ErrInvalidGrant
			}
			if err := increaseDesktopUserQuotaTx(tx, id, refund); err != nil {
				return err
			}
		} else if err := ensureDesktopUserTx(tx, id); err != nil {
			return err
		}
		cas := tx.Model(&model.DesktopAICharge{}).
			Where("id = ? AND reserved = ? AND status = ?", charge.Id, charge.Reserved, "reserved").
			Updates(map[string]any{"actual": actualUnits, "status": "settled"})
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return errChargeRace
		}
		return nil
	})
}

func (DatabaseQuotaLedger) Refund(ctx context.Context, reservation QuotaReservation) error {
	if err := validateDesktopReservation(reservation); err != nil {
		return err
	}
	if model.DB == nil {
		return ErrInvalidGrant
	}
	if reservation.AlreadyDone {
		return nil
	}
	id, err := strconv.Atoi(strings.TrimSpace(reservation.UserID))
	if err != nil || id <= 0 {
		return ErrInvalidGrant
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var charge model.DesktopAICharge
		if err := lockChargeRow(tx).Where("user_id = ? AND operation_id = ?", id, reservation.OperationID).First(&charge).Error; err != nil {
			return err
		}
		if err := validateDesktopCharge(&charge); err != nil {
			return err
		}
		if charge.Status != "reserved" {
			if charge.Reserved == reservation.Units && (charge.Status == "settled" || charge.Status == "refunded") {
				return nil
			}
			return errChargeRace
		}
		if charge.Reserved != reservation.Units || !validDesktopQuotaAmount(charge.Reserved) {
			return errChargeRace
		}
		if err := increaseDesktopUserQuotaTx(tx, id, charge.Reserved); err != nil {
			return err
		}
		cas := tx.Model(&model.DesktopAICharge{}).
			Where("id = ? AND reserved = ? AND status = ?", charge.Id, charge.Reserved, "reserved").
			Update("status", "refunded")
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return errChargeRace
		}
		return nil
	})
}

// RollbackReserve shrinks a still-reserved desktop charge after a durable
// relay reservation extension failed. The charge target in reservation is a
// CAS token; a concurrent extension must win or make this compensation fail
// closed rather than crediting an unrelated amount.
func (DatabaseQuotaLedger) RollbackReserve(ctx context.Context, reservation QuotaReservation, targetUnits int64) (QuotaReservation, error) {
	if reservation.AlreadyDone || targetUnits < 0 || targetUnits > int64(common.MaxQuota) || targetUnits > reservation.Units || model.DB == nil {
		return QuotaReservation{}, ErrInvalidGrant
	}
	if err := validateDesktopReservation(reservation); err != nil {
		return QuotaReservation{}, err
	}
	if targetUnits == reservation.Units {
		return reservation, nil
	}
	id, err := strconv.Atoi(strings.TrimSpace(reservation.UserID))
	if err != nil || id <= 0 {
		return QuotaReservation{}, ErrInvalidGrant
	}
	result := reservation
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var charge model.DesktopAICharge
		if err := lockChargeRow(tx).Where("user_id = ? AND operation_id = ?", id, reservation.OperationID).First(&charge).Error; err != nil {
			return err
		}
		if err := validateDesktopCharge(&charge); err != nil {
			return err
		}
		if charge.Status != "reserved" {
			if charge.Reserved == targetUnits && (charge.Status == "settled" || charge.Status == "refunded") {
				result.Units = targetUnits
				return nil
			}
			return errChargeRace
		}
		if charge.Reserved != reservation.Units {
			return errChargeRace
		}
		refund := charge.Reserved - targetUnits
		if !validDesktopQuotaAmount(refund) {
			return ErrInvalidGrant
		}
		if err := increaseDesktopUserQuotaTx(tx, id, refund); err != nil {
			return err
		}
		cas := tx.Model(&model.DesktopAICharge{}).
			Where("id = ? AND reserved = ? AND status = ?", charge.Id, charge.Reserved, "reserved").
			Update("reserved", targetUnits)
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return errChargeRace
		}
		result.Units = targetUnits
		result.AlreadyDone = false
		return nil
	})
	if err != nil {
		return QuotaReservation{}, err
	}
	return result, nil
}

// lockChargeRow mirrors model.lockForUpdate for the desktop charge path without
// exporting that helper. SQLite has no FOR UPDATE; single-writer serialization
// plus CAS/unique retries cover the race windows there.
func lockChargeRow(tx *gorm.DB) *gorm.DB {
	if common.UsingSQLite {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "unique") ||
		strings.Contains(lower, "duplicate") ||
		strings.Contains(lower, "idx_desktop_ai_charge_user_operation") ||
		strings.Contains(lower, "constraint failed")
}
