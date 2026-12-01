package service

import (
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionWalletDeductionRespectsGatewayMinorUnits(t *testing.T) {
	tests := []struct {
		name, currency              string
		available, minimum, fx, fee float64
		wantDeduction, wantGateway  float64
	}{
		{"fee qualifies at minimum", "CNY", 19.80, 1, 2, 2.5, 19.51, 1.01},
		{"sub-cent rounds to zero", "CNY", 19.99, 0, .1, 0, 19.95, .01},
		{"zero-decimal currencies", "JPY", 19.85, 1, 1, 0, 19.5, 1},
		{"three-decimal currencies", "KWD", 19.89, 0.2, 1, 0, 19.8, .2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deduction := maxSubscriptionWalletDeduction(20, tt.available, tt.minimum, tt.fee, tt.fx, tt.currency)
			require.Equal(t, tt.wantDeduction, deduction)
			_, gateway, err := calculateWalletGatewayAmount(subscriptionExternalAmount(20, deduction), tt.fee, tt.currency, tt.fx)
			require.NoError(t, err)
			require.Equal(t, tt.wantGateway, gateway)
		})
	}
	require.Equal(t, 20.0, maxSubscriptionWalletDeduction(20, 30, 100, 10, 1, "CNY"))
	require.Equal(t, 19.99, DeductibleRechargedBalance(19.99999999, 20))
}

func TestSubscriptionWalletRefundsBalanceFirstAndReconcilesCurrencyRounding(t *testing.T) {
	order := &dbent.PaymentOrder{
		Amount: 23, OrderType: payment.OrderTypeSubscription, PayAmount: 10,
		BalanceAmount: 20, BalanceStatus: walletStatusCaptured,
		ProviderSnapshot: map[string]any{"currency": "JPY"},
	}
	firstWallet, firstGateway := splitPaymentRefund(order, 21)
	require.Equal(t, 20.0, firstWallet)
	require.Equal(t, 3.0, firstGateway)
	order.BalanceStatus = walletStatusRefunded
	order.SettledRefundAmount = 21
	secondWallet, secondGateway := splitPaymentRefund(order, 1)
	require.Zero(t, secondWallet)
	require.Equal(t, 4.0, secondGateway)
	order.SettledRefundAmount = 22
	_, finalGateway := splitPaymentRefund(order, 1)
	require.Equal(t, 3.0, finalGateway)
}
