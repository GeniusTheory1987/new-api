package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const updateOptionTestKey = "TestUpdateOptionKey"

func useUpdateOptionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := DB
	previousMap := common.OptionMap
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// Each connection to :memory: is a separate database.
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Option{}, &SystemTask{}))
	DB = db
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		DB = previousDB
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousMap
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, sqlDB.Close())
	})
	return db
}

func countOptionsSyncTasks(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&SystemTask{}).Where("type = ?", SyncTaskType(SyncTopicOptions)).Count(&count).Error)
	return count
}

func TestUpdateOptionSuccessPersistsPublishesAndBumpsSyncTopic(t *testing.T) {
	db := useUpdateOptionTestDB(t)

	require.NoError(t, UpdateOption(updateOptionTestKey, "first"))
	assert.Equal(t, "first", requireOptionValue(t, db, updateOptionTestKey))
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "first", common.OptionMap[updateOptionTestKey])
	common.OptionMapRWMutex.RUnlock()
	assert.EqualValues(t, 1, countOptionsSyncTasks(t, db))

	require.NoError(t, UpdateOption(updateOptionTestKey, "second"))
	assert.Equal(t, "second", requireOptionValue(t, db, updateOptionTestKey))
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "second", common.OptionMap[updateOptionTestKey])
	common.OptionMapRWMutex.RUnlock()
	assert.EqualValues(t, 2, countOptionsSyncTasks(t, db))
}

func TestUpdateOptionReturnsErrorAndSkipsPublishWhenOptionsTableUnavailable(t *testing.T) {
	db := useUpdateOptionTestDB(t)

	require.NoError(t, UpdateOption(updateOptionTestKey, "before"))
	require.EqualValues(t, 1, countOptionsSyncTasks(t, db))
	require.NoError(t, db.Migrator().DropTable(&Option{}))

	err := UpdateOption(updateOptionTestKey, "after")
	require.Error(t, err)

	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "before", common.OptionMap[updateOptionTestKey])
	common.OptionMapRWMutex.RUnlock()
	assert.EqualValues(t, 1, countOptionsSyncTasks(t, db))
}

func TestUpdateOptionReturnsErrorAndSkipsPublishWhenSaveFails(t *testing.T) {
	db := useUpdateOptionTestDB(t)

	require.NoError(t, UpdateOption(updateOptionTestKey, "before"))
	require.EqualValues(t, 1, countOptionsSyncTasks(t, db))
	require.NoError(t, db.Exec(`
		CREATE TRIGGER fail_options_update
		BEFORE UPDATE ON options
		BEGIN
			SELECT RAISE(ABORT, 'options update blocked');
		END;
	`).Error)

	err := UpdateOption(updateOptionTestKey, "after")
	require.Error(t, err)

	assert.Equal(t, "before", requireOptionValue(t, db, updateOptionTestKey))
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "before", common.OptionMap[updateOptionTestKey])
	common.OptionMapRWMutex.RUnlock()
	assert.EqualValues(t, 1, countOptionsSyncTasks(t, db))
}
