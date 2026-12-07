package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/enttest"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/ent/redeemcode"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestMergeBalanceHistoryCodesIncludesAffiliateTransfersByDefault(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 3, 12, 0, 0, 0, time.UTC)
	older := now.Add(-2 * time.Hour)
	newer := now.Add(time.Hour)

	usedBy := int64(10)
	redeemCodes := []RedeemCode{
		{
			ID:        1,
			Type:      RedeemTypeBalance,
			Value:     8,
			Status:    StatusUsed,
			UsedBy:    &usedBy,
			UsedAt:    &now,
			CreatedAt: now,
		},
		{
			ID:        2,
			Type:      RedeemTypeConcurrency,
			Value:     1,
			Status:    StatusUsed,
			UsedBy:    &usedBy,
			UsedAt:    &older,
			CreatedAt: older,
		},
	}
	affiliateCodes := []RedeemCode{
		{
			ID:        -20,
			Type:      RedeemTypeAffiliateBalance,
			Value:     3.5,
			Status:    StatusUsed,
			UsedBy:    &usedBy,
			UsedAt:    &newer,
			CreatedAt: newer,
		},
	}

	got := mergeBalanceHistoryCodes(redeemCodes, affiliateCodes, pagination.PaginationParams{
		Page:     1,
		PageSize: 2,
	})

	require.Len(t, got, 2)
	require.Equal(t, RedeemTypeAffiliateBalance, got[0].Type)
	require.Equal(t, RedeemTypeBalance, got[1].Type)
}

func TestMergeBalanceHistoryCodesPaginatesAfterCombiningSources(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 5, 3, 12, 0, 0, 0, time.UTC)
	usedBy := int64(10)
	at := func(hours int) *time.Time {
		v := base.Add(time.Duration(hours) * time.Hour)
		return &v
	}

	got := mergeBalanceHistoryCodes(
		[]RedeemCode{
			{ID: 1, Type: RedeemTypeBalance, UsedBy: &usedBy, UsedAt: at(4), CreatedAt: *at(4)},
			{ID: 2, Type: RedeemTypeConcurrency, UsedBy: &usedBy, UsedAt: at(2), CreatedAt: *at(2)},
		},
		[]RedeemCode{
			{ID: -3, Type: RedeemTypeAffiliateBalance, UsedBy: &usedBy, UsedAt: at(3), CreatedAt: *at(3)},
			{ID: -4, Type: RedeemTypeAffiliateBalance, UsedBy: &usedBy, UsedAt: at(1), CreatedAt: *at(1)},
		},
		pagination.PaginationParams{Page: 2, PageSize: 2},
	)

	require.Len(t, got, 2)
	require.Equal(t, RedeemTypeConcurrency, got[0].Type)
	require.Equal(t, int64(-4), got[1].ID)
}

func TestMergeBalanceHistorySourcesTieBreaking(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	usedBy := int64(10)

	got := mergeBalanceHistorySources(
		pagination.PaginationParams{Page: 1, PageSize: 10},
		[]RedeemCode{{ID: 5, Code: "R-5", Type: RedeemTypeSubscription, UsedBy: &usedBy, UsedAt: &ts, CreatedAt: ts}},
		[]RedeemCode{{ID: -5, Code: "AFF-5", Type: RedeemTypeAffiliateBalance, UsedBy: &usedBy, UsedAt: &ts, CreatedAt: ts}},
		[]RedeemCode{{ID: -(paymentSubscriptionHistoryIDOffset + 5), Code: "sub2_5", Type: RedeemTypeSubscription, UsedBy: &usedBy, UsedAt: &ts, CreatedAt: ts}},
	)

	require.Len(t, got, 3)
	require.Equal(t, int64(5), got[0].ID)
	require.Equal(t, int64(-5), got[1].ID)
	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + 5), got[2].ID)
}

func newAdminBalanceHistoryTestClient(t *testing.T) (*dbent.Client, *sql.DB) {
	t.Helper()

	dbName := fmt.Sprintf(
		"file:%s?mode=memory&cache=shared",
		strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()),
	)
	db, err := sql.Open("sqlite", dbName)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	_, err = db.Exec("PRAGMA foreign_keys = ON")
	require.NoError(t, err)

	drv := entsql.OpenDB(dialect.SQLite, db)
	client := enttest.NewClient(t, enttest.WithOptions(dbent.Driver(drv)))
	t.Cleanup(func() { _ = client.Close() })

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS user_affiliate_ledger (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL,
			action TEXT NOT NULL,
			amount REAL NOT NULL,
			created_at TIMESTAMP NOT NULL
		)
	`)
	require.NoError(t, err)

	return client, db
}

type entBalanceHistoryRedeemRepo struct {
	client *dbent.Client
}

func (r *entBalanceHistoryRedeemRepo) Create(context.Context, *RedeemCode) error {
	panic("unexpected Create call")
}
func (r *entBalanceHistoryRedeemRepo) CreateBatch(context.Context, []RedeemCode) error {
	panic("unexpected CreateBatch call")
}
func (r *entBalanceHistoryRedeemRepo) GetByID(context.Context, int64) (*RedeemCode, error) {
	panic("unexpected GetByID call")
}
func (r *entBalanceHistoryRedeemRepo) GetByCode(context.Context, string) (*RedeemCode, error) {
	panic("unexpected GetByCode call")
}
func (r *entBalanceHistoryRedeemRepo) Update(context.Context, *RedeemCode) error {
	panic("unexpected Update call")
}
func (r *entBalanceHistoryRedeemRepo) BatchUpdate(context.Context, []int64, RedeemCodeBatchUpdateFields) (int64, error) {
	panic("unexpected BatchUpdate call")
}
func (r *entBalanceHistoryRedeemRepo) Delete(context.Context, int64) error {
	panic("unexpected Delete call")
}
func (r *entBalanceHistoryRedeemRepo) Use(context.Context, int64, int64) error {
	panic("unexpected Use call")
}
func (r *entBalanceHistoryRedeemRepo) List(context.Context, pagination.PaginationParams) ([]RedeemCode, *pagination.PaginationResult, error) {
	panic("unexpected List call")
}
func (r *entBalanceHistoryRedeemRepo) ListWithFilters(context.Context, pagination.PaginationParams, string, string, string) ([]RedeemCode, *pagination.PaginationResult, error) {
	panic("unexpected ListWithFilters call")
}
func (r *entBalanceHistoryRedeemRepo) ListByUser(context.Context, int64, int) ([]RedeemCode, error) {
	panic("unexpected ListByUser call")
}

func (r *entBalanceHistoryRedeemRepo) ListByUserPaginated(ctx context.Context, userID int64, params pagination.PaginationParams, codeType string) ([]RedeemCode, *pagination.PaginationResult, error) {
	q := r.client.RedeemCode.Query().Where(redeemcode.UsedByEQ(userID))
	if codeType != "" {
		q = q.Where(redeemcode.TypeEQ(codeType))
	}
	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.
		WithGroup().
		Offset(params.Offset()).
		Limit(params.Limit()).
		Order(dbent.Desc(redeemcode.FieldUsedAt), dbent.Desc(redeemcode.FieldID)).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := make([]RedeemCode, 0, len(rows))
	for _, m := range rows {
		notes := ""
		if m.Notes != nil {
			notes = *m.Notes
		}
		item := RedeemCode{
			ID:           m.ID,
			Code:         m.Code,
			Type:         m.Type,
			Value:        m.Value,
			Status:       m.Status,
			UsedBy:       m.UsedBy,
			UsedAt:       m.UsedAt,
			Notes:        notes,
			CreatedAt:    m.CreatedAt,
			ExpiresAt:    m.ExpiresAt,
			GroupID:      m.GroupID,
			ValidityDays: m.ValidityDays,
		}
		if m.Edges.Group != nil {
			item.Group = paymentSubscriptionGroupToService(m.Edges.Group)
		}
		out = append(out, item)
	}
	return out, &pagination.PaginationResult{
		Total:    int64(total),
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}

func (r *entBalanceHistoryRedeemRepo) SumPositiveBalanceByUser(ctx context.Context, userID int64) (float64, error) {
	rows, err := r.client.RedeemCode.Query().
		Where(
			redeemcode.UsedByEQ(userID),
			redeemcode.ValueGT(0),
			redeemcode.TypeIn(RedeemTypeBalance, AdjustmentTypeAdminBalance),
		).
		All(ctx)
	if err != nil {
		return 0, err
	}
	var sum float64
	for _, m := range rows {
		sum += m.Value
	}
	return sum, nil
}

func createTestBalanceHistoryOrder(
	t *testing.T,
	ctx context.Context,
	client *dbent.Client,
	user *dbent.User,
	outTradeNo string,
	orderType string,
	paymentType string,
	status string,
	balanceAmount float64,
	balanceStatus string,
	groupID *int64,
	days *int,
	createdAt time.Time,
	paidAt *time.Time,
	completedAt *time.Time,
) *dbent.PaymentOrder {
	t.Helper()
	return createTestBalanceHistoryOrderWithAmounts(
		t, ctx, client, user, outTradeNo, orderType, paymentType, status,
		20, 20, balanceAmount, balanceStatus, "", groupID, days, createdAt, paidAt, completedAt,
	)
}

func createTestBalanceHistoryOrderWithAmounts(
	t *testing.T,
	ctx context.Context,
	client *dbent.Client,
	user *dbent.User,
	outTradeNo string,
	orderType string,
	paymentType string,
	status string,
	amount float64,
	payAmount float64,
	balanceAmount float64,
	balanceStatus string,
	currency string,
	groupID *int64,
	days *int,
	createdAt time.Time,
	paidAt *time.Time,
	completedAt *time.Time,
) *dbent.PaymentOrder {
	t.Helper()
	b := client.PaymentOrder.Create().
		SetUserID(user.ID).
		SetUserEmail(user.Email).
		SetUserName(user.Username).
		SetAmount(amount).
		SetPayAmount(payAmount).
		SetBalanceAmount(balanceAmount).
		SetBalanceStatus(balanceStatus).
		SetRechargeCode("PAY-" + outTradeNo).
		SetOutTradeNo(outTradeNo).
		SetPaymentType(paymentType).
		SetPaymentTradeNo("TRADE-" + outTradeNo).
		SetOrderType(orderType).
		SetStatus(status).
		SetExpiresAt(createdAt.Add(30 * time.Minute)).
		SetClientIP("127.0.0.1").
		SetSrcHost("example.com").
		SetCreatedAt(createdAt)
	if currency != "" {
		b.SetProviderSnapshot(map[string]any{"currency": currency})
	}
	if groupID != nil {
		b.SetSubscriptionGroupID(*groupID)
	}
	if days != nil {
		b.SetSubscriptionDays(*days)
	}
	if paidAt != nil {
		b.SetPaidAt(*paidAt)
	}
	if completedAt != nil {
		b.SetCompletedAt(*completedAt)
	}
	order, err := b.Save(ctx)
	require.NoError(t, err)
	return order
}

func TestGetUserBalanceHistorySubscriptionMergesPaymentOrdersAndRedeemCodes(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("sub-buyer@example.com").
		SetUsername("subbuyer").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	otherUser, err := client.User.Create().
		SetEmail("other-buyer@example.com").
		SetUsername("otherbuyer").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	activeGroup, err := client.Group.Create().
		SetName("Claude Pro").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	deletedAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	deletedGroup, err := client.Group.Create().
		SetName("Deleted Sub Group").
		SetPlatform(PlatformOpenAI).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		SetDeletedAt(deletedAt).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Hour)
	t2 := base.Add(2 * time.Hour)
	t3 := base.Add(3 * time.Hour)
	t4 := base.Add(4 * time.Hour)
	t5 := base.Add(5 * time.Hour)
	t6 := base.Add(6 * time.Hour)
	d7, d14, d30, d60 := 7, 14, 30, 60

	// 1) Balance recharge code (ensures total_recharged stays 50 and is not returned for subscription filter)
	_, err = client.RedeemCode.Create().
		SetCode("BAL-50").
		SetType(RedeemTypeBalance).
		SetValue(50).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t6.Add(10 * time.Minute)).
		Save(ctx)
	require.NoError(t, err)

	// 2) Subscription redeem code (t2)
	redeemSub, err := client.RedeemCode.Create().
		SetCode("SUB-REDEEM-1").
		SetType(RedeemTypeSubscription).
		SetValue(0).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t2).
		SetGroupID(activeGroup.ID).
		SetValidityDays(d14).
		Save(ctx)
	require.NoError(t, err)

	// 3) Online paid & completed subscription order (t6)
	onlineOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_online_1", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &activeGroup.ID, &d30, t6.Add(-time.Minute), &t6, &t6)

	// 4) Pure-wallet subscription order (t5) + subscription_balance ledger entry
	walletOrder := createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_wallet_1", payment.OrderTypeSubscription, subscriptionWalletMethod, OrderStatusCompleted, 19.8, 0, 19.8, walletStatusCaptured, "", &activeGroup.ID, &d30, t5.Add(-time.Minute), &t5, &t5)
	_, err = client.RedeemCode.Create().
		SetCode(fmt.Sprintf("SUB-%d-charge", walletOrder.ID)).
		SetType(RedeemTypeSubscriptionBalance).
		SetValue(-19.8).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t5).
		Save(ctx)
	require.NoError(t, err)

	// 5) Mixed-wallet subscription order linked to soft-deleted group (t4)
	mixedOrder := createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_mixed_1", payment.OrderTypeSubscription, "wxpay", OrderStatusCompleted, 20, 10, 10, walletStatusCaptured, "CNY", &deletedGroup.ID, &d60, t4.Add(-time.Minute), &t4, &t4)

	// 6) Refunded after completion subscription order (t3)
	refundedCompletedOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_refunded_1", payment.OrderTypeSubscription, "stripe", OrderStatusRefunded, 0, walletStatusNone, &activeGroup.ID, &d30, t3.Add(-time.Minute), &t3, &t3)

	// 7) Legacy completed subscription order without completed_at (t1)
	legacyOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_legacy_1", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &activeGroup.ID, &d7, t1.Add(-time.Minute), &t1, nil)

	// Excluded orders:
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_pending", payment.OrderTypeSubscription, "alipay", OrderStatusPending, 0, walletStatusNone, &activeGroup.ID, &d30, t6, nil, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_expired", payment.OrderTypeSubscription, "alipay", OrderStatusExpired, 0, walletStatusNone, &activeGroup.ID, &d30, t6, nil, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_cancelled", payment.OrderTypeSubscription, "alipay", OrderStatusCancelled, 0, walletStatusNone, &activeGroup.ID, &d30, t6, nil, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_paid_only", payment.OrderTypeSubscription, "alipay", OrderStatusPaid, 0, walletStatusNone, &activeGroup.ID, &d30, t6, &t6, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_recharging", payment.OrderTypeSubscription, "alipay", OrderStatusRecharging, 0, walletStatusNone, &activeGroup.ID, &d30, t6, &t6, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_failed_none", payment.OrderTypeSubscription, "alipay", OrderStatusFailed, 0, walletStatusNone, &activeGroup.ID, &d30, t6, &t6, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_late_refund", payment.OrderTypeSubscription, "alipay", OrderStatusRefunded, 10, walletStatusReleased, &activeGroup.ID, &d30, t6, &t6, nil)
	createTestBalanceHistoryOrder(t, ctx, client, user, "bal_completed", payment.OrderTypeBalance, "alipay", OrderStatusCompleted, 0, walletStatusNone, nil, nil, t6, &t6, &t6)
	createTestBalanceHistoryOrder(t, ctx, client, otherUser, "sub2_other_user", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &activeGroup.ID, &d30, t6, &t6, &t6)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	page1, total, totalRecharged, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 3, RedeemTypeSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(6), total)
	require.InDelta(t, 120.0, totalRecharged, 1e-9)
	require.Len(t, page1, 3)

	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + onlineOrder.ID), page1[0].ID)
	require.Equal(t, "sub2_online_1", page1[0].Code)
	require.Equal(t, 30, page1[0].ValidityDays)
	require.NotNil(t, page1[0].Group)
	require.Equal(t, "Claude Pro", page1[0].Group.Name)
	require.NotNil(t, page1[0].PaymentAmount)
	require.InDelta(t, 20.0, *page1[0].PaymentAmount, 1e-9)
	require.NotNil(t, page1[0].PaymentPayAmount)
	require.InDelta(t, 20.0, *page1[0].PaymentPayAmount, 1e-9)
	require.NotNil(t, page1[0].PaymentBalanceAmount)
	require.InDelta(t, 0.0, *page1[0].PaymentBalanceAmount, 1e-9)
	require.Equal(t, "CNY", page1[0].PaymentCurrency)

	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + walletOrder.ID), page1[1].ID)
	require.Equal(t, "sub2_wallet_1", page1[1].Code)
	require.Equal(t, 30, page1[1].ValidityDays)
	require.NotNil(t, page1[1].PaymentAmount)
	require.InDelta(t, 19.8, *page1[1].PaymentAmount, 1e-9)
	require.NotNil(t, page1[1].PaymentPayAmount)
	require.InDelta(t, 0.0, *page1[1].PaymentPayAmount, 1e-9)
	require.NotNil(t, page1[1].PaymentBalanceAmount)
	require.InDelta(t, 19.8, *page1[1].PaymentBalanceAmount, 1e-9)
	require.Equal(t, "USD", page1[1].PaymentCurrency)

	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + mixedOrder.ID), page1[2].ID)
	require.Equal(t, "sub2_mixed_1", page1[2].Code)
	require.Equal(t, 60, page1[2].ValidityDays)
	require.NotNil(t, page1[2].Group)
	require.Equal(t, "Deleted Sub Group", page1[2].Group.Name)
	require.NotNil(t, page1[2].PaymentAmount)
	require.InDelta(t, 20.0, *page1[2].PaymentAmount, 1e-9)
	require.NotNil(t, page1[2].PaymentPayAmount)
	require.InDelta(t, 10.0, *page1[2].PaymentPayAmount, 1e-9)
	require.NotNil(t, page1[2].PaymentBalanceAmount)
	require.InDelta(t, 10.0, *page1[2].PaymentBalanceAmount, 1e-9)
	require.Equal(t, "CNY", page1[2].PaymentCurrency)

	page2, total2, totalRecharged2, err := svc.GetUserBalanceHistory(ctx, user.ID, 2, 3, RedeemTypeSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(6), total2)
	require.InDelta(t, 120.0, totalRecharged2, 1e-9)
	require.Len(t, page2, 3)

	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + refundedCompletedOrder.ID), page2[0].ID)
	require.Equal(t, "sub2_refunded_1", page2[0].Code)
	require.NotNil(t, page2[0].PaymentAmount)

	require.Equal(t, redeemSub.ID, page2[1].ID)
	require.Equal(t, "SUB-REDEEM-1", page2[1].Code)
	require.Equal(t, 14, page2[1].ValidityDays)
	require.NotNil(t, page2[1].Group)
	require.Equal(t, "Claude Pro", page2[1].Group.Name)
	require.Nil(t, page2[1].PaymentAmount)
	require.Nil(t, page2[1].PaymentPayAmount)
	require.Nil(t, page2[1].PaymentBalanceAmount)
	require.Empty(t, page2[1].PaymentCurrency)

	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + legacyOrder.ID), page2[2].ID)
	require.Equal(t, "sub2_legacy_1", page2[2].Code)
	require.Equal(t, 7, page2[2].ValidityDays)
	require.NotNil(t, page2[2].Group)
	require.Equal(t, "Claude Pro", page2[2].Group.Name)
}

func TestGetUserBalanceHistoryAllTypesMergesRedeemAffiliateAndPaymentSubscriptions(t *testing.T) {
	client, db := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("all-types@example.com").
		SetUsername("alltypes").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("All Types Sub").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Hour)
	t2 := base.Add(2 * time.Hour)
	t3 := base.Add(3 * time.Hour)
	t4 := base.Add(4 * time.Hour)
	t5 := base.Add(5 * time.Hour)
	d30 := 30

	_, err = client.RedeemCode.Create().
		SetCode("BAL-1").
		SetType(RedeemTypeBalance).
		SetValue(25).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t1).
		Save(ctx)
	require.NoError(t, err)

	_, err = client.RedeemCode.Create().
		SetCode("SUB-REDEEM-ALL").
		SetType(RedeemTypeSubscription).
		SetValue(0).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t2).
		SetGroupID(subGroup.ID).
		SetValidityDays(15).
		Save(ctx)
	require.NoError(t, err)

	_, err = client.RedeemCode.Create().
		SetCode("SUB-1-charge").
		SetType(RedeemTypeSubscriptionBalance).
		SetValue(-10).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t4).
		Save(ctx)
	require.NoError(t, err)

	subOrder := createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_all_types_1", payment.OrderTypeSubscription, subscriptionWalletMethod, OrderStatusCompleted, 10, 0, 10, walletStatusCaptured, "", &subGroup.ID, &d30, t5.Add(-time.Minute), &t5, &t5)

	// Insert affiliate transfer sharing the exact same numeric primary key as subOrder.ID to prove synthetic IDs stay disjoint.
	_, err = db.ExecContext(ctx,
		`INSERT INTO user_affiliate_ledger (id, user_id, action, amount, created_at) VALUES (?, ?, 'transfer', ?, ?)`,
		subOrder.ID, user.ID, 6.5, t3,
	)
	require.NoError(t, err)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	page1, total, totalRecharged, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 3, "")
	require.NoError(t, err)
	require.Equal(t, int64(5), total)
	require.InDelta(t, 25.0, totalRecharged, 1e-9)
	require.Len(t, page1, 3)
	require.Equal(t, []string{RedeemTypeSubscription, RedeemTypeSubscriptionBalance, RedeemTypeAffiliateBalance}, []string{page1[0].Type, page1[1].Type, page1[2].Type})
	require.Equal(t, "sub2_all_types_1", page1[0].Code)
	require.Equal(t, -(paymentSubscriptionHistoryIDOffset + subOrder.ID), page1[0].ID)
	require.Equal(t, -subOrder.ID, page1[2].ID)
	require.NotEqual(t, page1[0].ID, page1[2].ID)

	page2, total2, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 2, 3, "")
	require.NoError(t, err)
	require.Equal(t, int64(5), total2)
	require.Len(t, page2, 2)
	require.Equal(t, []string{RedeemTypeSubscription, RedeemTypeBalance}, []string{page2[0].Type, page2[1].Type})
	require.Equal(t, "SUB-REDEEM-ALL", page2[0].Code)
	require.Equal(t, "BAL-1", page2[1].Code)

	// Other specific type filters stay isolated from payment subscription entries.
	subBalItems, subBalTotal, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeSubscriptionBalance)
	require.NoError(t, err)
	require.Equal(t, int64(1), subBalTotal)
	require.Len(t, subBalItems, 1)
	require.Equal(t, RedeemTypeSubscriptionBalance, subBalItems[0].Type)

	balItems, balTotal, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeBalance)
	require.NoError(t, err)
	require.Equal(t, int64(1), balTotal)
	require.Len(t, balItems, 1)
	require.Equal(t, RedeemTypeBalance, balItems[0].Type)

	affItems, affTotal, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeAffiliateBalance)
	require.NoError(t, err)
	require.Equal(t, int64(1), affTotal)
	require.Len(t, affItems, 1)
	require.Equal(t, RedeemTypeAffiliateBalance, affItems[0].Type)
}

func TestPaymentOrderHasSubscriptionAssignmentAuditPostgresSQL(t *testing.T) {
	t.Parallel()

	d := entsql.Dialect(dialect.Postgres)
	sel := d.Select("*").From(d.Table(paymentorder.Table))
	for _, pred := range buildFulfilledPaymentSubscriptionPredicates(42) {
		pred(sel)
	}
	query, args := sel.Query()

	require.NotContains(t, query, "`")
	require.NotContains(t, query, "detail::jsonb")
	require.NotContains(t, query, "json_valid")
	require.NotContains(t, query, "json_extract")
	require.Contains(t, query, `EXISTS (SELECT 1 FROM "payment_audit_logs" WHERE "payment_audit_logs"."order_id" = CAST("payment_orders"."id" AS TEXT) AND ("payment_audit_logs"."action" IN ($5, $6) OR (("payment_audit_logs"."action" LIKE $7 OR "payment_audit_logs"."action" LIKE $8) AND "payment_audit_logs"."detail" ~ $9)))`)
	require.Equal(t, []any{
		int64(42),
		payment.OrderTypeSubscription,
		OrderStatusCompleted,
		walletStatusCaptured,
		"SUBSCRIPTION_ASSIGNED",
		"SUBSCRIPTION_SUCCESS",
		"REFUND_PREP:%",
		"REFUND_PENDING:%",
		refundAuditPriorOrderCompletedRegex,
	}, args)
}

func TestGetUserBalanceHistorySubscriptionAuditRetentionAcrossFailureAndRefund(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("audit-sub@example.com").
		SetUsername("auditsub").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Audit Sub Group").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 3, 12, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Hour)
	t2 := base.Add(2 * time.Hour)
	t3 := base.Add(3 * time.Hour)
	t4 := base.Add(4 * time.Hour)
	days := 30

	// 1) Pure-online order failed in post-assignment step: FAILED + NONE + completed_at=nil, has SUBSCRIPTION_ASSIGNED audit.
	failedOnlineAssigned := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_online_fail_assigned", payment.OrderTypeSubscription, "alipay", OrderStatusFailed, 0, walletStatusNone, &subGroup.ID, &days, t1.Add(-time.Minute), &t1, nil)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(failedOnlineAssigned.ID, 10)).
		SetAction("SUBSCRIPTION_ASSIGNED").
		Save(ctx)
	require.NoError(t, err)

	// 2) Order having BOTH SUBSCRIPTION_ASSIGNED and SUBSCRIPTION_SUCCESS must appear only once.
	bothAuditsOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_both_audits", payment.OrderTypeSubscription, "alipay", OrderStatusFailed, 0, walletStatusNone, &subGroup.ID, &days, t2.Add(-time.Minute), &t2, nil)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(bothAuditsOrder.ID, 10)).
		SetAction("SUBSCRIPTION_ASSIGNED").
		Save(ctx)
	require.NoError(t, err)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(bothAuditsOrder.ID, 10)).
		SetAction("SUBSCRIPTION_SUCCESS").
		Save(ctx)
	require.NoError(t, err)

	// 3) Mixed-wallet order failed post-assignment: FAILED + CAPTURED + completed_at=nil, has SUBSCRIPTION_ASSIGNED audit.
	mixedOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_mixed_fail_refund", payment.OrderTypeSubscription, "wxpay", OrderStatusFailed, 10, walletStatusCaptured, &subGroup.ID, &days, t3.Add(-time.Minute), &t3, nil)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(mixedOrder.ID, 10)).
		SetAction("SUBSCRIPTION_ASSIGNED").
		Save(ctx)
	require.NoError(t, err)

	// 4) Late-paid PAYMENT_AFTER_EXPIRY order (never granted subscription) must stay excluded both before and after refund.
	latePaidOrder := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_late_expiry", payment.OrderTypeSubscription, "alipay", OrderStatusFailed, 10, walletStatusReleased, &subGroup.ID, &days, t4.Add(-time.Minute), &t4, nil)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(latePaidOrder.ID, 10)).
		SetAction("PAYMENT_AFTER_EXPIRY").
		Save(ctx)
	require.NoError(t, err)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	// Initial check: orders 1, 2, 3 included once each; order 4 excluded.
	items, total, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(3), total)
	require.Len(t, items, 3)
	require.Equal(t, []string{"sub2_mixed_fail_refund", "sub2_both_audits", "sub2_online_fail_assigned"}, []string{items[0].Code, items[1].Code, items[2].Code})

	// Mixed-wallet order partially refunded covering wallet share (balance_status -> REFUNDED, completed_at still nil).
	_, err = client.PaymentOrder.UpdateOneID(mixedOrder.ID).
		SetStatus(OrderStatusPartiallyRefunded).
		SetBalanceStatus(walletStatusRefunded).
		Save(ctx)
	require.NoError(t, err)

	// Late-paid order also refunded after expiry.
	_, err = client.PaymentOrder.UpdateOneID(latePaidOrder.ID).
		SetStatus(OrderStatusRefunded).
		Save(ctx)
	require.NoError(t, err)

	itemsAfterPartial, totalAfterPartial, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(3), totalAfterPartial)
	require.Len(t, itemsAfterPartial, 3)
	require.Equal(t, []string{"sub2_mixed_fail_refund", "sub2_both_audits", "sub2_online_fail_assigned"}, []string{itemsAfterPartial[0].Code, itemsAfterPartial[1].Code, itemsAfterPartial[2].Code})

	// Mixed-wallet order fully refunded (status -> REFUNDED, balance_status -> REFUNDED, completed_at still nil).
	_, err = client.PaymentOrder.UpdateOneID(mixedOrder.ID).
		SetStatus(OrderStatusRefunded).
		Save(ctx)
	require.NoError(t, err)

	itemsAfterFull, totalAfterFull, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, RedeemTypeSubscription)
	require.NoError(t, err)
	require.Equal(t, int64(3), totalAfterFull)
	require.Len(t, itemsAfterFull, 3)
	require.Equal(t, []string{"sub2_mixed_fail_refund", "sub2_both_audits", "sub2_online_fail_assigned"}, []string{itemsAfterFull[0].Code, itemsAfterFull[1].Code, itemsAfterFull[2].Code})

	// All-types view also stays consistent with total == 3 and excludes late-paid order.
	allItems, allTotal, _, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, "")
	require.NoError(t, err)
	require.Equal(t, int64(3), allTotal)
	require.Len(t, allItems, 3)
}

func TestGetUserBalanceHistorySameTimestampPaginationNoDuplicatesOrGaps(t *testing.T) {
	client, db := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("same-ts@example.com").
		SetUsername("samets").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Same TS Group").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	sameTS := time.Date(2026, 6, 4, 15, 30, 0, 0, time.UTC)
	days := 30

	o1 := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_same_1", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &subGroup.ID, &days, sameTS, &sameTS, &sameTS)
	o2 := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_same_2", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &subGroup.ID, &days, sameTS, &sameTS, &sameTS)
	o3 := createTestBalanceHistoryOrder(t, ctx, client, user, "sub2_same_3", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, walletStatusNone, &subGroup.ID, &days, sameTS, &sameTS, &sameTS)
	require.Less(t, o1.ID, o2.ID)
	require.Less(t, o2.ID, o3.ID)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	var gotSubCodes []string
	for page := 1; page <= 3; page++ {
		items, total, _, err := svc.GetUserBalanceHistory(ctx, user.ID, page, 1, RedeemTypeSubscription)
		require.NoError(t, err)
		require.Equal(t, int64(3), total)
		require.Len(t, items, 1)
		gotSubCodes = append(gotSubCodes, items[0].Code)
	}
	require.Equal(t, []string{"sub2_same_3", "sub2_same_2", "sub2_same_1"}, gotSubCodes)

	// Add 3 affiliate ledger rows with the exact same timestamp and paginate pageSize=1 across all 6 rows.
	for _, affID := range []int64{18, 19, 20} {
		_, err = db.ExecContext(ctx,
			`INSERT INTO user_affiliate_ledger (id, user_id, action, amount, created_at) VALUES (?, ?, 'transfer', ?, ?)`,
			affID, user.ID, 1.5, sameTS,
		)
		require.NoError(t, err)
	}

	var gotAllCodes []string
	for page := 1; page <= 6; page++ {
		items, total, _, err := svc.GetUserBalanceHistory(ctx, user.ID, page, 1, "")
		require.NoError(t, err)
		require.Equal(t, int64(6), total)
		require.Len(t, items, 1)
		gotAllCodes = append(gotAllCodes, items[0].Code)
	}
	require.Equal(t, []string{"AFF-20", "AFF-19", "AFF-18", "sub2_same_3", "sub2_same_2", "sub2_same_1"}, gotAllCodes)
}

func TestGetUserBalanceHistoryTotalRechargedSubscriptionOnlyUser(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("sub-only@example.com").
		SetUsername("subonly").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Sub Only Pro").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Hour)
	t2 := base.Add(2 * time.Hour)
	days := 30

	// 1) Pure online USD order (no redeem_codes at all)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_usd_only", payment.OrderTypeSubscription, "stripe", OrderStatusCompleted, 29.99, 29.99, 0, walletStatusNone, "USD", &subGroup.ID, &days, t1.Add(-time.Minute), &t1, &t1)
	// 2) Pure online CNY order (pay_amount is 108.50 CNY, USD order amount is 15.01 -> total_recharged must count 15.01 USD)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_cny_only", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 15.01, 108.50, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t2.Add(-time.Minute), &t2, &t2)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	for _, filter := range []string{"", RedeemTypeSubscription, RedeemTypeBalance, RedeemTypeAffiliateBalance, RedeemTypeConcurrency} {
		items, total, totalRecharged, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, filter)
		require.NoError(t, err, "filter=%q", filter)
		require.InDelta(t, 45.0, totalRecharged, 1e-9, "filter=%q", filter)
		if filter == "" || filter == RedeemTypeSubscription {
			require.Equal(t, int64(2), total, "filter=%q", filter)
			require.Len(t, items, 2, "filter=%q", filter)
			require.Equal(t, "sub2_cny_only", items[0].Code)
			require.NotNil(t, items[0].PaymentAmount)
			require.InDelta(t, 15.01, *items[0].PaymentAmount, 1e-9)
			require.NotNil(t, items[0].PaymentPayAmount)
			require.InDelta(t, 108.50, *items[0].PaymentPayAmount, 1e-9)
			require.Equal(t, "CNY", items[0].PaymentCurrency)

			require.Equal(t, "sub2_usd_only", items[1].Code)
			require.NotNil(t, items[1].PaymentAmount)
			require.InDelta(t, 29.99, *items[1].PaymentAmount, 1e-9)
			require.Equal(t, "USD", items[1].PaymentCurrency)
		} else {
			require.Equal(t, int64(0), total, "filter=%q", filter)
			require.Empty(t, items, "filter=%q", filter)
		}
	}
}

func TestGetUserBalanceHistoryTotalRechargedMixedWalletAndExclusions(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("mixed-sub@example.com").
		SetUsername("mixedsub").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	otherUser, err := client.User.Create().
		SetEmail("other-sub@example.com").
		SetUsername("othersub").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Mixed Sub Pro").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Hour)
	t2 := base.Add(2 * time.Hour)
	t3 := base.Add(3 * time.Hour)
	t4 := base.Add(4 * time.Hour)
	days := 30

	// 1) Balance redeem (+50) & admin deduction (-5, ignored by SumPositiveBalanceByUser)
	_, err = client.RedeemCode.Create().
		SetCode("BAL-50-MIX").
		SetType(RedeemTypeBalance).
		SetValue(50).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t1).
		Save(ctx)
	require.NoError(t, err)
	_, err = client.RedeemCode.Create().
		SetCode("ADM-DEDUCT-5").
		SetType(AdjustmentTypeAdminBalance).
		SetValue(-5).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t1.Add(time.Minute)).
		Save(ctx)
	require.NoError(t, err)

	// 2) Pure-wallet subscription ($19.80, balance_amount=$19.80 -> external 0)
	pureWalletOrder := createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_pure_wallet", payment.OrderTypeSubscription, subscriptionWalletMethod, OrderStatusCompleted, 19.80, 0, 19.80, walletStatusCaptured, "", &subGroup.ID, &days, t2.Add(-time.Minute), &t2, &t2)
	_, err = client.RedeemCode.Create().
		SetCode(fmt.Sprintf("SUB-%d-charge", pureWalletOrder.ID)).
		SetType(RedeemTypeSubscriptionBalance).
		SetValue(-19.80).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t2).
		Save(ctx)
	require.NoError(t, err)

	// 3) Mixed subscription ($30.00 total, $20.00 wallet, 72.00 CNY external -> +10.00 USD external)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_mixed_cny", payment.OrderTypeSubscription, "wxpay", OrderStatusCompleted, 30.00, 72.00, 20.00, walletStatusCaptured, "CNY", &subGroup.ID, &days, t3.Add(-time.Minute), &t3, &t3)

	// 4) Subscription wallet refund ledger entry (+20.00) must not inflate total_recharged
	_, err = client.RedeemCode.Create().
		SetCode("SUB-REFUND-20").
		SetType(RedeemTypeSubscriptionBalance).
		SetValue(20.00).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(t4).
		Save(ctx)
	require.NoError(t, err)

	// 5) Edge cases: zero amount & balance_amount > amount should contribute 0 (never negative)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_zero_amt", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 0, 0, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, &t4, &t4)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_over_wallet", payment.OrderTypeSubscription, subscriptionWalletMethod, OrderStatusCompleted, 10, 0, 15, walletStatusCaptured, "", &subGroup.ID, &days, t4, &t4, &t4)

	// 6) Excluded orders: unfulfilled, late-expiry, balance order, other user order
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_pending_ex", payment.OrderTypeSubscription, "alipay", OrderStatusPending, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, nil, nil)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_expired_ex", payment.OrderTypeSubscription, "alipay", OrderStatusExpired, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, nil, nil)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_cancelled_ex", payment.OrderTypeSubscription, "alipay", OrderStatusCancelled, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, nil, nil)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_paid_ex", payment.OrderTypeSubscription, "alipay", OrderStatusPaid, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, &t4, nil)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_recharging_ex", payment.OrderTypeSubscription, "alipay", OrderStatusRecharging, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, &t4, nil)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_failed_ex", payment.OrderTypeSubscription, "alipay", OrderStatusFailed, 40, 280, 0, walletStatusNone, "CNY", &subGroup.ID, &days, t4, &t4, nil)
	lateOrder := createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "sub2_late_ex", payment.OrderTypeSubscription, "alipay", OrderStatusRefunded, 40, 280, 10, walletStatusReleased, "CNY", &subGroup.ID, &days, t4, &t4, nil)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(lateOrder.ID, 10)).
		SetAction("PAYMENT_AFTER_EXPIRY").
		Save(ctx)
	require.NoError(t, err)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, user, "bal_order_ex", payment.OrderTypeBalance, "alipay", OrderStatusCompleted, 100, 700, 0, walletStatusNone, "CNY", nil, nil, t4, &t4, &t4)
	createTestBalanceHistoryOrderWithAmounts(t, ctx, client, otherUser, "sub2_other_ex", payment.OrderTypeSubscription, "alipay", OrderStatusCompleted, 99, 99, 0, walletStatusNone, "USD", &subGroup.ID, &days, t4, &t4, &t4)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	for _, filter := range []string{"", RedeemTypeSubscription, RedeemTypeBalance, RedeemTypeAffiliateBalance, RedeemTypeSubscriptionBalance} {
		_, _, totalRecharged, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 20, filter)
		require.NoError(t, err, "filter=%q", filter)
		require.InDelta(t, 60.0, totalRecharged, 1e-9, "filter=%q", filter)
	}
}

func TestPaymentSubscriptionExternalAmountSumPostgresSQL(t *testing.T) {
	t.Parallel()

	d := entsql.Dialect(dialect.Postgres)
	sel := d.Select(paymentSubscriptionExternalAmountSumAggregate()(d.Select().From(d.Table(paymentorder.Table)))).
		From(d.Table(paymentorder.Table))
	for _, pred := range buildFulfilledPaymentSubscriptionPredicates(42) {
		pred(sel)
	}
	query, args := sel.Query()

	require.NotContains(t, query, "`")
	require.NotContains(t, query, "detail::jsonb")
	require.NotContains(t, strings.ToUpper(query), "GREATEST(")
	require.NotContains(t, strings.ToUpper(query), "MAX(")
	require.Contains(t, query, `COALESCE(SUM(CASE WHEN "payment_orders"."amount" <= 0 THEN 0 WHEN "payment_orders"."balance_amount" <= 0 THEN "payment_orders"."amount" WHEN "payment_orders"."amount" > "payment_orders"."balance_amount" THEN "payment_orders"."amount" - "payment_orders"."balance_amount" ELSE 0 END), 0)`)
	require.Contains(t, query, `EXISTS (SELECT 1 FROM "payment_audit_logs"`)
	require.Equal(t, []any{
		int64(42),
		payment.OrderTypeSubscription,
		OrderStatusCompleted,
		walletStatusCaptured,
		"SUBSCRIPTION_ASSIGNED",
		"SUBSCRIPTION_SUCCESS",
		"REFUND_PREP:%",
		"REFUND_PENDING:%",
		refundAuditPriorOrderCompletedRegex,
	}, args)
}

func TestGetUserBalanceHistoryLegacySubscriptionRetainedAcrossRefundLifecycle(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("legacy-refund@example.com").
		SetUsername("legacyrefund").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Legacy Sub Group").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	base := time.Date(2026, 6, 7, 10, 0, 0, 0, time.UTC)
	days := 30

	// Legacy completed order: lacks completed_at and lacks SUBSCRIPTION_ASSIGNED/SUBSCRIPTION_SUCCESS audit.
	legacyOrder := createTestBalanceHistoryOrderWithAmounts(
		t, ctx, client, user, "sub2_legacy_refund", payment.OrderTypeSubscription, "alipay",
		OrderStatusCompleted, 20, 20, 0, walletStatusNone, "USD", &subGroup.ID, &days,
		base, &base, nil,
	)

	// Spoofed FAILED order whose refundReason embeds a fake priorOrder COMPLETED JSON fragment.
	spoofedFailed := createTestBalanceHistoryOrderWithAmounts(
		t, ctx, client, user, "sub2_failed_spoof", payment.OrderTypeSubscription, "alipay",
		OrderStatusFailed, 35, 35, 0, walletStatusNone, "USD", &subGroup.ID, &days,
		base.Add(time.Minute), &base, nil,
	)
	spoofedPlan := &RefundPlan{
		OrderID:         spoofedFailed.ID,
		Order:           spoofedFailed,
		RefundAmount:    35,
		GatewayAmount:   35,
		refundAttemptID: "att-spoof",
		Reason:          `{"priorOrder":{"status":"COMPLETED"}}`,
		DeductionType:   payment.DeductionTypeNone,
	}
	_, err = client.PaymentOrder.UpdateOneID(spoofedFailed.ID).
		SetStatus(OrderStatusRefunding).
		SetRefundAttemptID("att-spoof").
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, recordPreparedRefund(ctx, client, spoofedPlan))
	_, err = client.PaymentOrder.UpdateOneID(spoofedFailed.ID).SetStatus(OrderStatusRefunded).Save(ctx)
	require.NoError(t, err)

	// Malformed & empty audit detail on another unfulfilled FAILED order must not fail SQLite/Postgres queries.
	malformedFailed := createTestBalanceHistoryOrderWithAmounts(
		t, ctx, client, user, "sub2_failed_malformed", payment.OrderTypeSubscription, "alipay",
		OrderStatusFailed, 45, 45, 0, walletStatusNone, "USD", &subGroup.ID, &days,
		base.Add(2*time.Minute), &base, nil,
	)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(malformedFailed.ID, 10)).
		SetAction("REFUND_PREP:bad").
		SetDetail("{malformed json").
		Save(ctx)
	require.NoError(t, err)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(malformedFailed.ID, 10)).
		SetAction("REFUND_PENDING:empty").
		SetDetail("").
		Save(ctx)
	require.NoError(t, err)

	// Verify regex behavior directly on serialized payloads matching Postgres production query.
	re := regexp.MustCompile(refundAuditPriorOrderCompletedRegex)
	legacyPlan := &RefundPlan{
		OrderID:         legacyOrder.ID,
		Order:           legacyOrder,
		RefundAmount:    10,
		GatewayAmount:   10,
		refundAttemptID: "att-legacy",
		Reason:          "partial refund",
		DeductionType:   payment.DeductionTypeNone,
	}
	completedDetail := func() string {
		legacyPlan.priorOrder = snapshotRefundOrder(legacyOrder)
		legacyPlan.durablePreparation = true
		b, marshalErr := json.Marshal(refundAttemptDetail(legacyPlan, ""))
		require.NoError(t, marshalErr)
		return string(b)
	}()
	spoofedDetail, err := json.Marshal(refundAttemptDetail(spoofedPlan, ""))
	require.NoError(t, err)
	require.True(t, re.MatchString(completedDetail))
	require.False(t, re.MatchString(string(spoofedDetail)))
	require.False(t, re.MatchString("{malformed json"))
	require.False(t, re.MatchString(""))

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	assertLegacyRetained := func(stage string) {
		t.Helper()
		for _, filter := range []string{"", RedeemTypeSubscription} {
			items, total, totalRecharged, listErr := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, filter)
			require.NoError(t, listErr, "stage=%s filter=%q", stage, filter)
			require.Equal(t, int64(1), total, "stage=%s filter=%q", stage, filter)
			require.Equal(t, 20.0, totalRecharged, "stage=%s filter=%q", stage, filter)
			require.Len(t, items, 1, "stage=%s filter=%q", stage, filter)
			require.Equal(t, "sub2_legacy_refund", items[0].Code, "stage=%s filter=%q", stage, filter)
			require.NotNil(t, items[0].PaymentAmount)
			require.Equal(t, 20.0, *items[0].PaymentAmount)
		}
	}

	// Stage 1: before refund (COMPLETED, no completed_at, no assignment audit)
	assertLegacyRetained("before_refund")

	// Stage 2: REFUNDING with REFUND_PREP:<attemptID> written via recordPreparedRefund
	legacyOrder, err = client.PaymentOrder.UpdateOneID(legacyOrder.ID).
		SetStatus(OrderStatusRefunding).
		SetRefundAttemptID("att-legacy").
		Save(ctx)
	require.NoError(t, err)
	legacyPlan.Order = legacyOrder
	legacyPlan.priorOrder = nil
	legacyPlan.durablePreparation = false
	// Restore prior status on snapshot source before recordPreparedRefund, matching PrepareRefund flow.
	legacyOrderBeforeClaim := *legacyOrder
	legacyOrderBeforeClaim.Status = OrderStatusCompleted
	legacyPlan.Order = &legacyOrderBeforeClaim
	require.NoError(t, recordPreparedRefund(ctx, client, legacyPlan))
	assertLegacyRetained("refunding_prep")

	// Stage 3: REFUND_PENDING with REFUND_PENDING:<attemptID>
	_, err = client.PaymentOrder.UpdateOneID(legacyOrder.ID).
		SetStatus(OrderStatusRefundPending).
		Save(ctx)
	require.NoError(t, err)
	_, err = client.PaymentAuditLog.Create().
		SetOrderID(strconv.FormatInt(legacyOrder.ID, 10)).
		SetAction("REFUND_PENDING:att-legacy").
		SetDetail(completedDetail).
		Save(ctx)
	require.NoError(t, err)
	assertLegacyRetained("refund_pending")

	// Stage 4: PARTIALLY_REFUNDED
	_, err = client.PaymentOrder.UpdateOneID(legacyOrder.ID).
		SetStatus(OrderStatusPartiallyRefunded).
		SetRefundAmount(10).
		SetSettledRefundAmount(10).
		Save(ctx)
	require.NoError(t, err)
	assertLegacyRetained("partially_refunded")

	// Stage 5: REFUNDED
	_, err = client.PaymentOrder.UpdateOneID(legacyOrder.ID).
		SetStatus(OrderStatusRefunded).
		SetRefundAmount(20).
		SetSettledRefundAmount(20).
		Save(ctx)
	require.NoError(t, err)
	assertLegacyRetained("refunded")
}

func TestGetUserBalanceHistoryTotalRechargedRoundsSubscriptionSubCentFloatNoise(t *testing.T) {
	client, _ := newAdminBalanceHistoryTestClient(t)
	ctx := context.Background()

	user, err := client.User.Create().
		SetEmail("float-noise@example.com").
		SetUsername("floatnoise").
		SetPasswordHash("hash").
		SetRole(RoleUser).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	subGroup, err := client.Group.Create().
		SetName("Float Noise Group").
		SetPlatform(PlatformAnthropic).
		SetSubscriptionType(SubscriptionTypeSubscription).
		SetStatus(StatusActive).
		Save(ctx)
	require.NoError(t, err)

	ts := time.Date(2026, 6, 8, 10, 0, 0, 0, time.UTC)
	days := 30
	// In SQLite floating-point arithmetic, 19.99 - 19.70 yields 0.28999999999999915.
	createTestBalanceHistoryOrderWithAmounts(
		t, ctx, client, user, "sub2_float_noise", payment.OrderTypeSubscription, "alipay",
		OrderStatusCompleted, 19.99, 2.0, 19.70, walletStatusCaptured, "CNY", &subGroup.ID, &days,
		ts, &ts, &ts,
	)

	svc := &adminServiceImpl{
		entClient:      client,
		redeemCodeRepo: &entBalanceHistoryRedeemRepo{client: client},
	}

	_, _, totalRecharged, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, "")
	require.NoError(t, err)
	require.Equal(t, 0.29, totalRecharged)

	// Sub-cent precision in redeem_codes balance entries must still be preserved.
	_, err = client.RedeemCode.Create().
		SetCode("BAL-MICRO").
		SetType(RedeemTypeBalance).
		SetValue(1.123456).
		SetStatus(StatusUsed).
		SetUsedBy(user.ID).
		SetUsedAt(ts.Add(time.Minute)).
		Save(ctx)
	require.NoError(t, err)

	_, _, totalWithMicro, err := svc.GetUserBalanceHistory(ctx, user.ID, 1, 10, "")
	require.NoError(t, err)
	require.Equal(t, 1.413456, totalWithMicro)
}
