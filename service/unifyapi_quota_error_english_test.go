package service

import (
	"net/http"
	"testing"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupWalletQuotaErrorTest(t *testing.T, quota int) int {
	t.Helper()
	previousDB, previousRedis := model.DB, common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Tenant{}, &model.UserSubscription{}, &model.SubscriptionPlan{}))
	model.DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		_ = sqlDB.Close()
	})
	user := &model.User{
		Username: "wallet-user",
		Password: "unused-password-hash",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    quota,
	}
	require.NoError(t, db.Create(user).Error)
	return user.Id
}

func requireEnglishBalanceRefusal(t *testing.T, apiErr *types.NewAPIError) string {
	t.Helper()
	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	msg := apiErr.Error()
	for _, r := range msg {
		require.Falsef(t, unicode.Is(unicode.Han, r), "customer-facing balance error must be English, got %q", msg)
	}
	require.Contains(t, msg, "insufficient balance")
	require.Contains(t, msg, "top up")
	return msg
}

func TestWalletRefusalWhenReservationExceedsBalanceIsEnglish(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	userID := setupWalletQuotaErrorTest(t, 100)

	session, apiErr := NewBillingSession(c, &relaycommon.RelayInfo{UserId: userID}, 1000)

	require.Nil(t, session)
	msg := requireEnglishBalanceRefusal(t, apiErr)
	require.Contains(t, msg, "needs")
	require.Contains(t, msg, "remaining balance")
}

func TestWalletRefusalWhenBalanceIsEmptyIsEnglish(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	userID := setupWalletQuotaErrorTest(t, 0)

	session, apiErr := NewBillingSession(c, &relaycommon.RelayInfo{UserId: userID}, 1000)

	require.Nil(t, session)
	requireEnglishBalanceRefusal(t, apiErr)
}
