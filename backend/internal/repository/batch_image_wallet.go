package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func lockBatchImageWallet(ctx context.Context, tx *sql.Tx, batchID string) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 254))`, batchID)
	return err
}

func reserveUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	if cmd.HoldAmount <= 0 {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	if err := lockBatchImageWallet(ctx, tx, cmd.BatchID); err != nil {
		return nil, err
	}
	var balance, frozen float64
	err := tx.QueryRowContext(ctx, `
		WITH locked AS (
			SELECT id, LEAST(recharged_balance, balance) AS available,
			       GREATEST(0, $1 - (balance - LEAST(recharged_balance, balance))) AS principal
			FROM users WHERE id = $2 AND deleted_at IS NULL AND balance >= $1
			FOR UPDATE
		), changed AS (
			UPDATE users AS u
			SET balance = u.balance - $1,
			    recharged_balance = locked.available - locked.principal,
			    frozen_balance = u.frozen_balance + $1,
			    updated_at = NOW()
			FROM locked WHERE u.id = locked.id
			RETURNING u.balance, u.frozen_balance, locked.principal
		), recorded AS (
			INSERT INTO batch_image_wallet_holds (batch_id, user_id, api_key_id, amount, principal)
			SELECT $3, $2, $4, $1, principal FROM changed
			RETURNING batch_id
		)
		SELECT balance, frozen_balance FROM changed CROSS JOIN recorded
	`, cmd.HoldAmount, cmd.UserID, cmd.BatchID, cmd.APIKeyID).Scan(&balance, &frozen)
	if err == nil {
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if exists, existsErr := userExistsForBilling(ctx, tx, cmd.UserID); existsErr != nil {
		return nil, existsErr
	} else if !exists {
		return nil, service.ErrUserNotFound
	}
	return nil, service.ErrBatchImageInsufficientBalance
}

func captureUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	if cmd.ActualAmount > cmd.HoldAmount {
		return nil, service.ErrBatchImageSettlementCostExceedsHold
	}
	return settleBatchImageWallet(ctx, tx, cmd, cmd.ActualAmount, false)
}

func releaseUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	return settleBatchImageWallet(ctx, tx, cmd, 0, true)
}

func settleBatchImageWallet(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand, cost float64, release bool) (*service.BatchImageBalanceHoldResult, error) {
	if cmd.HoldAmount <= 0 {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	if err := lockBatchImageWallet(ctx, tx, cmd.BatchID); err != nil {
		return nil, err
	}
	var holdUser, holdKey int64
	var amount, principal float64
	var settled bool
	err := tx.QueryRowContext(ctx, `
		SELECT user_id, api_key_id, amount, principal, settled
		FROM batch_image_wallet_holds WHERE batch_id = $1
	`, cmd.BatchID).Scan(&holdUser, &holdKey, &amount, &principal, &settled)
	if errors.Is(err, sql.ErrNoRows) {
		// Reservations created before the migration have no proven principal.
		// Validate the original hold and the opposite terminal operation before
		// touching the user's aggregate frozen balance.
		held, err := batchImageHoldClaimExists(ctx, tx, service.BatchImageHoldRequestID(cmd.BatchID), cmd.APIKeyID)
		if err != nil {
			return nil, err
		}
		if !held {
			if release {
				return nil, nil // Roll back the release claim so a later hold can still be released.
			}
			return nil, errors.New("batch image capture has no reservation")
		}
		opposite := service.BatchImageReleaseRequestID(cmd.BatchID)
		if release {
			opposite = service.BatchImageCaptureRequestID(cmd.BatchID)
		}
		alreadySettled, err := batchImageHoldClaimExists(ctx, tx, opposite, cmd.APIKeyID)
		if err != nil || alreadySettled {
			return nil, err
		}
		amount = cmd.HoldAmount
	} else if err != nil {
		return nil, err
	} else if holdUser != cmd.UserID || holdKey != cmd.APIKeyID || amount != cmd.HoldAmount {
		return nil, service.ErrUsageBillingRequestConflict
	} else if settled {
		if release {
			return nil, nil
		}
		return nil, errors.New("batch image reservation already released")
	}

	var balance, frozen float64
	err = tx.QueryRowContext(ctx, `
		UPDATE users
		SET balance = balance + ($1 - $2),
		    recharged_balance = LEAST(recharged_balance, GREATEST(balance, 0)) + LEAST($3, $1 - $2),
		    frozen_balance = frozen_balance - $1,
		    updated_at = NOW()
		WHERE id = $4 AND deleted_at IS NULL AND frozen_balance >= $1
		RETURNING balance, frozen_balance
	`, amount, cost, principal, cmd.UserID).Scan(&balance, &frozen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("batch image frozen balance is insufficient")
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE batch_image_wallet_holds SET settled = TRUE WHERE batch_id = $1`, cmd.BatchID); err != nil {
		return nil, err
	}
	return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
}
