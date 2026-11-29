package ent

import (
	"context"
	"strings"

	"entgo.io/ent/dialect"
)

// WalletSQL also supports the SQLite dialect used by service tests.
func WalletSQL(client *Client, query string) string {
	if client.Driver().Dialect() == dialect.SQLite {
		return strings.NewReplacer("LEAST(", "MIN(", "GREATEST(", "MAX(", "NOW()", "CURRENT_TIMESTAMP").Replace(query)
	}
	return query
}

// CreditWallet anchors eligibility to the balance before any positive
// mutation. principal is zero for gifts and is bounded by the credited amount.
func CreditWallet(ctx context.Context, client *Client, userID int64, amount, principal float64, trackRecharge bool) (bool, error) {
	recharge := 0.0
	if trackRecharge {
		recharge = amount
	}
	result, err := client.ExecContext(ctx, WalletSQL(client, `
		UPDATE users
		SET balance = balance + $1,
		    recharged_balance = LEAST(recharged_balance, GREATEST(balance, 0)) + $2,
		    total_recharged = total_recharged + $3,
		    updated_at = NOW()
		WHERE id = $4 AND deleted_at IS NULL
	`), amount, principal, recharge, userID)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
