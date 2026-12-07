package dto

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRedeemCodeFromServiceAdmin_PaymentFieldsSerialization(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	usedBy := int64(7)
	groupID := int64(3)

	t.Run("includes payment amount fields for subscription payment order", func(t *testing.T) {
		amount := 29.99
		payAmount := 0.0
		balanceAmount := 29.99

		rc := &service.RedeemCode{
			ID:                   -1000000000001,
			Code:                 "sub2_wallet_zero_pay",
			Type:                 service.RedeemTypeSubscription,
			Value:                30,
			Status:               service.StatusUsed,
			UsedBy:               &usedBy,
			UsedAt:               &now,
			CreatedAt:            now,
			GroupID:              &groupID,
			ValidityDays:         30,
			PaymentAmount:        &amount,
			PaymentPayAmount:     &payAmount,
			PaymentBalanceAmount: &balanceAmount,
			PaymentCurrency:      "USD",
		}

		adminDTO := RedeemCodeFromServiceAdmin(rc)
		raw, err := json.Marshal(adminDTO)
		require.NoError(t, err)

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.InDelta(t, 29.99, decoded["amount"], 1e-9)
		require.InDelta(t, 0.0, decoded["pay_amount"], 1e-9)
		require.InDelta(t, 29.99, decoded["balance_amount"], 1e-9)
		require.Equal(t, "USD", decoded["currency"])

		// Modifying source pointer after mapping does not mutate DTO copy.
		amount = 999
		require.InDelta(t, 29.99, *adminDTO.Amount, 1e-9)

		// User-facing DTO must not expose admin payment fields.
		userDTO := RedeemCodeFromService(rc)
		userRaw, err := json.Marshal(userDTO)
		require.NoError(t, err)
		var userDecoded map[string]any
		require.NoError(t, json.Unmarshal(userRaw, &userDecoded))
		_, hasAmount := userDecoded["amount"]
		_, hasPayAmount := userDecoded["pay_amount"]
		_, hasBalanceAmount := userDecoded["balance_amount"]
		_, hasCurrency := userDecoded["currency"]
		require.False(t, hasAmount)
		require.False(t, hasPayAmount)
		require.False(t, hasBalanceAmount)
		require.False(t, hasCurrency)
	})

	t.Run("omits payment fields for regular redeem codes", func(t *testing.T) {
		rc := &service.RedeemCode{
			ID:           12,
			Code:         "SUB-REDEEM-12",
			Type:         service.RedeemTypeSubscription,
			Value:        0,
			Status:       service.StatusUsed,
			UsedBy:       &usedBy,
			UsedAt:       &now,
			CreatedAt:    now,
			GroupID:      &groupID,
			ValidityDays: 14,
		}

		adminDTO := RedeemCodeFromServiceAdmin(rc)
		raw, err := json.Marshal(adminDTO)
		require.NoError(t, err)

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(raw, &decoded))
		_, hasAmount := decoded["amount"]
		_, hasPayAmount := decoded["pay_amount"]
		_, hasBalanceAmount := decoded["balance_amount"]
		_, hasCurrency := decoded["currency"]
		require.False(t, hasAmount)
		require.False(t, hasPayAmount)
		require.False(t, hasBalanceAmount)
		require.False(t, hasCurrency)
	})
}
