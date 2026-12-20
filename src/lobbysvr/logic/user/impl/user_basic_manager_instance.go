package lobbysvr_logic_user_impl

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	private_protocol_common "github.com/atframework/atsf4g-go/src/component/protocol/private/common/protocol/common"
	private_protocol_config "github.com/atframework/atsf4g-go/src/component/protocol/private/config/protocol/config"
	private_protocol_log "github.com/atframework/atsf4g-go/src/component/protocol/private/log/protocol/log"
	private_protocol_pbdesc "github.com/atframework/atsf4g-go/src/component/protocol/private/pbdesc/protocol/pbdesc"
	public_protocol_common "github.com/atframework/atsf4g-go/src/component/protocol/public/common/protocol/common"
	public_protocol_config "github.com/atframework/atsf4g-go/src/component/protocol/public/config/protocol/config"
	public_protocol_pbdesc "github.com/atframework/atsf4g-go/src/component/protocol/public/pbdesc/protocol/pbdesc"

	config "github.com/atframework/atsf4g-go/src/component/config"
	db "github.com/atframework/atsf4g-go/src/component/db"

	data "github.com/atframework/atsf4g-go/src/lobbysvr/data"

	cd "github.com/atframework/atsf4g-go/src/component/dispatcher"

	logic_condition "github.com/atframework/atsf4g-go/src/lobbysvr/logic/condition"
	logic_quest "github.com/atframework/atsf4g-go/src/lobbysvr/logic/quest"
	logic_unlock "github.com/atframework/atsf4g-go/src/lobbysvr/logic/unlock"
	logic_user "github.com/atframework/atsf4g-go/src/lobbysvr/logic/user"
)

func init() {
	var _ logic_user.UserBasicManager = (*UserBasicManager)(nil)
	data.RegisterUserModuleManagerCreator[logic_user.UserBasicManager](func(_ctx cd.RpcContext,
		owner *data.User,
	) data.UserModuleManagerImpl {
		return CreateUserBasicManager(owner)
	})

	registerCondition()
	registerQuestProgressHandlers()
}

type UserBasicManager struct {
	data.UserModuleManagerBase

	dirtyExp         bool
	dirtyUserInfo    bool
	dirtyUserOptions bool
	dirtyUserProfile bool

	dirtyLevelUpRewards map[int32]map[int64]*public_protocol_common.DItemInstance
	userOptions         *private_protocol_pbdesc.UserOptionsData
}

func CreateUserBasicManager(owner *data.User) *UserBasicManager {
	ret := &UserBasicManager{
		UserModuleManagerBase: *data.CreateUserModuleManagerBase(owner),
	}

	return ret
}

func (m *UserBasicManager) InitFromDB(_ctx cd.RpcContext, _dbUser *private_protocol_pbdesc.DatabaseTableUser) cd.RpcResult {
	m.userOptions = _dbUser.GetOptionsData()
	if m.userOptions == nil {
		m.userOptions = &private_protocol_pbdesc.UserOptionsData{}
	}
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) DumpToDB(_ctx cd.RpcContext, dbUser *private_protocol_pbdesc.DatabaseTableUser) cd.RpcResult {
	dbUser.OptionsData = m.userOptions
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) CreateInit(ctx cd.RpcContext, versionType uint32) {
	m.GetOwner().MutableUserData().UserLevel = 1
	m.GetOwner().MutableUserData().UserExp = 0
}

func (m *UserBasicManager) RefreshLimitSecond(_ctx cd.RpcContext) {
}

func (m *UserBasicManager) DumpUserInfo() *public_protocol_pbdesc.DUserInfo {
	loginInfo := m.GetOwner().GetUserLogin()
	return &public_protocol_pbdesc.DUserInfo{
		UserLevel: m.GetUserLevel(),
		UserStat: &public_protocol_pbdesc.DUserStat{
			RegisterTime:  loginInfo.GetBusinessRegisterTime(),
			LastLoginTime: loginInfo.GetBusinessLoginTime(),
		},
	}
}

func (m *UserBasicManager) DumpUserOptions() *public_protocol_pbdesc.DUserOptions {
	return m.userOptions.GetCustomOptions()
}

func (m *UserBasicManager) insertDirtyHandle() {
	m.GetOwner().InsertDirtyHandleIfNotExists(m,
		func(ctx cd.RpcContext, dirty *data.UserDirtyData) bool {
			ret := false
			dirtyData := dirty.MutableNormalDirtyChangeMessage()
			if m.dirtyExp {
				dirtyData.MutableDirtyItems().AppendItem(&public_protocol_common.DItemInstance{
					ItemBasic: &public_protocol_common.DItemBasic{
						TypeId: int32(public_protocol_common.EnItemVirtualItemType_EN_ITEM_VIRTUAL_ITEM_TYPE_USER_EXP),
						Count:  m.GetUserExp(),
					},
				})
				ret = true
			}

			if m.dirtyUserInfo {
				dirtyData.UserInfo = m.DumpUserInfo()
				ret = true
			}

			if m.dirtyUserOptions {
				dirtyData.UserOptions = m.GetUserClientOptions()
				ret = true
			}

			if m.dirtyUserProfile {
				dirtyData.UserProfile = m.GetOwner().GetAccountInfo().GetProfile()
				ret = true
			}

			var dirtyLevelUpRewards *public_protocol_common.DItemAutoReward = nil
			for _, rewardItems := range m.dirtyLevelUpRewards {
				if rewardItems == nil {
					continue
				}
				for _, itemInst := range rewardItems {
					if dirtyLevelUpRewards == nil {
						dirtyLevelUpRewards = &public_protocol_common.DItemAutoReward{}
						dirtyLevelUpRewards.ReasonType = &public_protocol_common.DItemAutoReward_UserLevelUp{
							UserLevelUp: m.GetUserLevel(),
						}
						dirtyData.MutableAutoRewards().AppendAndReverseRewards(len(rewardItems), dirtyLevelUpRewards)
					}

					if itemInst.GetItemBasic() != nil {
						dirtyLevelUpRewards.AppendRewardItems(itemInst.GetItemBasic())
						ret = true
					}
				}
			}

			return ret
		},
		func(_ctx cd.RpcContext) {
			m.dirtyExp = false
			m.dirtyUserInfo = false
			m.dirtyUserOptions = false
			m.dirtyUserProfile = false
			clear(m.dirtyLevelUpRewards)
		},
	)
}

func (m *UserBasicManager) CheckAddUserExp(_ctx cd.RpcContext, v int64) data.Result {
	if v < 0 {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}
	// 奖励经验永远为true
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) CheckSubUserExp(ctx cd.RpcContext, v int64) data.Result {
	if v < 0 {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	if m.GetUserExp() < v {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_ITEM_NOT_ENOUGH)
	}

	return cd.CreateRpcResultOk()
}

// m.dirtyLevelUpRewards
func (m *UserBasicManager) mergeLevelUpRewardDirtyData(item *public_protocol_common.DItemInstance) {
	if m == nil || item == nil {
		return
	}

	if m.dirtyLevelUpRewards == nil {
		m.dirtyLevelUpRewards = make(map[int32]map[int64]*public_protocol_common.DItemInstance, 1)
	}

	typeId := item.GetItemBasic().GetTypeId()
	guid := item.GetItemBasic().GetGuid()
	count := item.GetItemBasic().GetCount()

	typeMap, ok := m.dirtyLevelUpRewards[typeId]
	if !ok {
		typeMap = make(map[int64]*public_protocol_common.DItemInstance, 1)
		m.dirtyLevelUpRewards[typeId] = typeMap
	}

	existingItem, ok := typeMap[guid]
	if !ok || existingItem == nil {
		typeMap[guid] = item.Clone()
		return
	} else {
		existingItem.MutableItemBasic().Count += count
	}
}

func (m *UserBasicManager) addLevelUpReward(ctx cd.RpcContext, cfg *public_protocol_config.Readonly_ExcelUserLevel) {
	if cfg == nil {
		return
	}

	if cfg.GetLevelUpReward().Len() == 0 {
		return
	}

	rewardInstances, _ := m.GetOwner().GenerateMultipleItemInstancesFromCfgOffset(ctx, cfg.GetLevelUpReward(), true)
	if len(rewardInstances) == 0 {
		return
	}

	batchAddGuard, result := m.GetOwner().CheckAddItem(ctx, rewardInstances)
	if result.IsOK() {
		m.GetOwner().AddItem(ctx, batchAddGuard, &data.ItemFlowReason{
			MajorReason: int32(public_protocol_common.EnItemFlowReasonMajorType_EN_ITEM_FLOW_REASON_MAJOR_USER),
			MinorReason: int32(public_protocol_common.EnItemFlowReasonMinorType_EN_ITEM_FLOW_REASON_MINOR_USER_LEVEL_UP_REWARD),
			Parameter:   int64(cfg.GetLevel()),
		})

		for _, itemInst := range rewardInstances {
			m.mergeLevelUpRewardDirtyData(itemInst)
		}
		return
	}

	result.LogError(ctx, "batch check add item failed")

	for _, itemInst := range rewardInstances {
		singleAddGuard, result := m.GetOwner().CheckAddItem(ctx, []*public_protocol_common.DItemInstance{itemInst})
		if result.IsOK() {
			m.GetOwner().AddItem(ctx, singleAddGuard, &data.ItemFlowReason{
				MajorReason: int32(public_protocol_common.EnItemFlowReasonMajorType_EN_ITEM_FLOW_REASON_MAJOR_USER),
				MinorReason: int32(public_protocol_common.EnItemFlowReasonMinorType_EN_ITEM_FLOW_REASON_MINOR_USER_LEVEL_UP_REWARD),
				Parameter:   int64(cfg.GetLevel()),
			})

			m.mergeLevelUpRewardDirtyData(itemInst)
			continue
		}

		result.LogError(ctx, "single check add item failed",
			"type_id", itemInst.GetItemBasic().GetTypeId(), "item_count", itemInst.GetItemBasic().GetCount())
	}
}

func (m *UserBasicManager) AddUserExp(ctx cd.RpcContext, v int64) data.Result {
	if v < 0 {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	if v == 0 {
		return cd.CreateRpcResultOk()
	}

	configGroup := config.GetConfigManager().GetCurrentConfigGroup()
	userExpConfigIndex := configGroup.GetCustomIndex().GetUserExpLevelConfigIndex()
	if userExpConfigIndex == nil {
		return cd.CreateRpcResultError(fmt.Errorf("Can not find UserExpLevelConfigIndex"), public_protocol_pbdesc.EnErrorCode_EN_ERR_SYSTEM)
	}

	oldLevel := m.GetUserLevel()
	oldExp := m.GetUserExp()
	newExp := oldExp
	hasDirty := false
	if oldExp < userExpConfigIndex.MaxExp {
		if oldExp+v > userExpConfigIndex.MaxExp {
			newExp = userExpConfigIndex.MaxExp
		} else {
			newExp = oldExp + v
		}

		hasDirty = true
		m.dirtyExp = true
		m.GetOwner().MutableUserData().UserExp = newExp
	}

	checkLevelUp := m.GetUserLevel()
	for checkLevelUp < userExpConfigIndex.MaxLevel {
		checkLevelUp++

		levelConfig := configGroup.GetExcelUserLevelByLevel(int32(checkLevelUp))
		if levelConfig == nil {
			ctx.LogWarn("user level configure is missing", "level", checkLevelUp)
			continue
		}

		if newExp < levelConfig.GetExp() {
			break
		}

		// 升级
		m.GetOwner().MutableUserData().UserLevel = uint32(checkLevelUp)
		hasDirty = true
		m.dirtyUserInfo = true

		// 升级奖励
		m.addLevelUpReward(ctx, levelConfig)
	}

	// 触发任务 玩家升级
	if oldLevel != m.GetUserLevel() {
		questMgr := data.UserGetModuleManager[logic_quest.UserQuestManager](m.GetOwner())
		if questMgr != nil {
			questMgr.QuestTriggerEvent(ctx, private_protocol_pbdesc.QuestTriggerParams_EnParamID_PlayerLevel,
				&private_protocol_pbdesc.QuestTriggerParams{
					Param: &private_protocol_pbdesc.QuestTriggerParams_PlayerLevel{
						PlayerLevel: &private_protocol_pbdesc.QuestTriggerParamsLevel{
							PreLevel: int64(oldLevel),
							CurLevel: int64(m.GetUserLevel()),
						},
					},
				})
		}

		unlockMgr := data.UserGetModuleManager[logic_unlock.UserUnlockManager](m.GetOwner())
		if unlockMgr != nil {
			unlockMgr.OnUserUnlockRangeDataChange(ctx, public_protocol_common.DFunctionUnlockCondition_EnConditionTypeID_PlayerLevel,
				int64(oldLevel), int64(m.GetUserLevel()))
		}

		log := private_protocol_log.OperationSupportSystemLog{}
		levelChange := log.MutableLog().MutableUserLevelChangeFlow()
		levelChange.AfterLevel = int32(m.GetUserLevel())
		levelChange.BeforeLevel = int32(oldLevel)
		m.GetOwner().SendUserOssLog(ctx, &log)
	}

	if hasDirty {
		m.insertDirtyHandle()

		ctx.LogDebug("user level upgrade", "new_level", m.GetUserLevel(), "new_exp", newExp,
			"old_level", oldLevel, "old_exp", oldExp)
	}

	// TODO: OSS经营分析统计
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) SubUserExp(_ctx cd.RpcContext, v int64) data.Result {
	if v < 0 {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	if v == 0 {
		return cd.CreateRpcResultOk()
	}

	if m.GetUserExp() < v {
		m.GetOwner().MutableUserData().UserExp = 0
	} else {
		m.GetOwner().MutableUserData().UserExp -= v
	}

	m.insertDirtyHandle()

	// TODO: OSS经营分析统计
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) GetUserExp() int64 {
	return m.GetOwner().GetUserData().GetUserExp()
}

func (m *UserBasicManager) GetUserLevel() uint32 {
	return m.GetOwner().GetUserData().GetUserLevel()
}

func (m *UserBasicManager) GmResetUserExp(ctx cd.RpcContext, v int64) data.Result {
	if v < 0 {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	m.GetOwner().MutableUserData().UserExp = 0
	m.GetOwner().MutableUserData().UserLevel = 1

	return m.AddUserExp(ctx, v)
}

func (m *UserBasicManager) ForeachItem(fn func(item *public_protocol_common.DItemInstance) bool) bool {
	if fn == nil {
		return true
	}

	inst := &public_protocol_common.DItemInstance{
		ItemBasic: &public_protocol_common.DItemBasic{
			TypeId: int32(public_protocol_common.EnItemVirtualItemType_EN_ITEM_VIRTUAL_ITEM_TYPE_USER_EXP),
			Count:  m.GetUserExp(),
		},
	}

	return fn(inst)
}

func (m *UserBasicManager) GetAttributesCacheVersion() int64 {
	return 0
}

var userBasicGetGmWhiteList map[string]struct{}

func UserBasicGetGmWhiteList() map[string]struct{} {
	if userBasicGetGmWhiteList == nil {
		userBasicGetGmWhiteList = make(map[string]struct{})
	}
	return userBasicGetGmWhiteList
}

func (m *UserBasicManager) AllowGMCmd() bool {
	lobbySvrCfg := config.GetServerConfig[*private_protocol_config.Readonly_LobbyServerCfg](config.GetConfigManager().GetCurrentConfigGroup())
	if lobbySvrCfg == nil {
		return false
	}

	if lobbySvrCfg.GetEnableGm() {
		return true
	}

	// 白名单额外允许
	_, existed := UserBasicGetGmWhiteList()[m.GetOwner().GetOpenId()]
	return existed
}

func (m *UserBasicManager) GetUserClientOptions() *public_protocol_pbdesc.DUserOptions {
	if m == nil {
		return nil
	}

	return m.userOptions.GetCustomOptions()
}

func (m *UserBasicManager) UpdateUserClientOptions(ctx cd.RpcContext, opts *public_protocol_pbdesc.DUserOptions) data.Result {
	if opts == nil {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	sizeLimit := config.GetConfigManager().GetCurrentConfigGroup().GetCustomIndex().GetConstIndex().GetUserOptionsMaxSize()
	if proto.Size(opts) > int(sizeLimit) {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_USER_CLIENT_OPTIONS_SIZE_LIMIT)
	}

	m.userOptions.CustomOptions = opts.Clone()

	m.dirtyUserOptions = true
	m.insertDirtyHandle()
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) Rename(ctx cd.AwaitableContext, newName string, expectCostItems []*public_protocol_common.DItemBasic) data.Result {
	if newName == m.GetOwner().GetAccountInfo().GetProfile().GetNickName() || newName == "" {
		return cd.CreateRpcResultOk()
	}

	// 检查是否包含制表符或空格
	if strings.ContainsAny(newName, " \t") {
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_INVALID_PARAM)
	}

	// 检查长度合法
	nameConfig := config.GetConfigManager().GetCurrentConfigGroup().GetCustomIndex().GetConstIndex().GetUserNameConfig()
	if !nameConfig.IsNil() && (nameConfig.GetMinLength() > 0 || nameConfig.GetMaxLength() > 0) {
		nameLen := int32(utf8.RuneCount([]byte(newName)))
		if nameConfig.GetMaxLength() > 0 && nameLen > nameConfig.GetMaxLength() {
			return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_NAME_LENGTH_INVALID)
		}
		if nameConfig.GetMinLength() > 0 && nameLen < nameConfig.GetMinLength() {
			return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_NAME_LENGTH_INVALID)
		}
	}

	// 检查消耗
	costItems := config.GetConfigManager().GetCurrentConfigGroup().GetCustomIndex().GetConstIndex().GetRenameCost()
	defaultName := m.GetOwner().GetAccountInfo().GetProfile().GetNickName() == ""
	if costItems.Len() != 0 && !defaultName {
		result := m.GetOwner().CheckCostItemCfg(ctx, expectCostItems, costItems)
		if result.IsError() {
			ctx.LogError("check cost item failed", "error", result.GetResponseCode())
			return result
		}

		_, result = m.GetOwner().CheckSubItem(ctx, expectCostItems)
		if result.IsError() {
			ctx.LogError("check sub item failed", "error", result.GetResponseCode())
			return result
		}
	}
	// 检查名字重复
	table := &private_protocol_pbdesc.DatabaseTableNameMapping{
		TypeId: uint32(private_protocol_common.NameMappingType_EN_NAME_MAPPING_TYPE_USER_NICKNAME),
		Name:   newName,
		ZoneId: m.GetOwner().GetZoneId(),
		MappingData: &private_protocol_pbdesc.DatabaseNameMappingBlobData{
			MappingType: &private_protocol_pbdesc.DatabaseNameMappingBlobData_UserMapping{
				UserMapping: &private_protocol_pbdesc.UserMappingData{
					UserId: m.GetOwner().GetUserId(),
					ZoneId: m.GetOwner().GetZoneId(),
				},
			},
		},
	}
	result, _ := db.DatabaseTableNameMappingAddTypeIdZoneIdName(ctx, table)
	if result.IsError() {
		if result.GetResponseCode() == int32(public_protocol_pbdesc.EnErrorCode_EN_ERR_DB_RECORD_EXIST) {
			return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_NAME_DUPLICATE)
		}
		return result
	}
	// 扣除消耗
	if costItems.Len() != 0 && !defaultName {
		result = m.GetOwner().CheckCostItemCfg(ctx, expectCostItems, costItems)
		if result.IsError() {
			ctx.LogError("check cost item failed", "error", result.GetResponseCode())
			// 少数情况 清空名字
			db.DatabaseTableNameMappingDelWithTypeIdZoneIdName(ctx,
				uint32(private_protocol_common.NameMappingType_EN_NAME_MAPPING_TYPE_USER_NICKNAME),
				m.GetOwner().GetZoneId(),
				newName)
			return result
		}

		subGuard, result := m.GetOwner().CheckSubItem(ctx, expectCostItems)
		if result.IsError() {
			ctx.LogError("check sub item failed", "error", result.GetResponseCode())
			db.DatabaseTableNameMappingDelWithTypeIdZoneIdName(ctx,
				uint32(private_protocol_common.NameMappingType_EN_NAME_MAPPING_TYPE_USER_NICKNAME),
				m.GetOwner().GetZoneId(),
				newName)
			return result
		}

		m.GetOwner().SubItem(ctx, subGuard, &data.ItemFlowReason{
			MajorReason: int32(public_protocol_common.EnItemFlowReasonMajorType_EN_ITEM_FLOW_REASON_MAJOR_USER),
			MinorReason: int32(public_protocol_common.EnItemFlowReasonMinorType_EN_ITEM_FLOW_REASON_MINOR_USER_RENAME),
			Parameter:   0,
		})
	}
	// 删除旧名
	if !defaultName {
		db.DatabaseTableNameMappingDelWithTypeIdZoneIdName(ctx,
			uint32(private_protocol_common.NameMappingType_EN_NAME_MAPPING_TYPE_USER_NICKNAME),
			m.GetOwner().GetZoneId(),
			m.GetOwner().GetAccountInfo().GetProfile().GetNickName())
	}
	{
		log := private_protocol_log.OperationSupportSystemLog{}
		log.MutableLog().MutableRenameFlow().BeforeName = m.GetOwner().GetAccountInfo().GetProfile().GetNickName()
		log.MutableLog().MutableRenameFlow().AfterName = newName
		m.GetOwner().SendUserOssLog(ctx, &log)
	}
	// 改名字
	m.GetOwner().GetAccountInfo().MutableProfile().NickName = newName
	m.MarkUserProfileDirty()
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) EditProfileCard(ctx cd.AwaitableContext, profileCard string) data.Result {
	if profileCard == m.GetOwner().GetAccountInfo().GetProfile().GetProfileCard() {
		return cd.CreateRpcResultOk()
	}

	// 检查长度合法
	textConfig := config.GetConfigManager().GetCurrentConfigGroup().GetCustomIndex().GetConstIndex().GetUserProfileCardConfig()
	if !textConfig.IsNil() && (textConfig.GetMinLength() > 0 || textConfig.GetMaxLength() > 0) {
		textLen := int32(utf8.RuneCount([]byte(profileCard)))
		if textConfig.GetMaxLength() > 0 && textLen > textConfig.GetMaxLength() {
			return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_NAME_LENGTH_INVALID)
		}
		if textConfig.GetMinLength() > 0 && textLen < textConfig.GetMinLength() {
			return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_NAME_LENGTH_INVALID)
		}
	}

	m.GetOwner().GetAccountInfo().MutableProfile().ProfileCard = profileCard
	m.MarkUserProfileDirty()
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) EditAvatar(ctx cd.AwaitableContext, avatar string) data.Result {
	if avatar == m.GetOwner().GetAccountInfo().GetProfile().GetAvatar() {
		return cd.CreateRpcResultOk()
	}

	m.GetOwner().GetAccountInfo().MutableProfile().Avatar = avatar
	m.MarkUserProfileDirty()
	return cd.CreateRpcResultOk()
}

func (m *UserBasicManager) MarkUserProfileDirty() {
	if m == nil {
		return
	}

	m.dirtyUserProfile = true
	m.insertDirtyHandle()
}

func registerCondition() {
	logic_condition.AddRuleChecker(public_protocol_common.GetTypeIDDConditionRule_LoginChannel(), checkRuleUserLoginChannel, nil)
	logic_condition.AddRuleChecker(public_protocol_common.GetTypeIDDConditionRule_SystemPlatform(), checkRuleUserSystemPlatform, nil)
	logic_condition.AddRuleChecker(public_protocol_common.GetTypeIDDConditionRule_UserLevel(), checkRuleUserLevelStatic, checkRuleUserLevelDynamic)
}

func registerQuestProgressHandlers() {
	logic_quest.RegisterProgressHandler(public_protocol_config.DQuestConditionProgress_EnProgressParamID_PlayerLevelReach,
		questInitPlayerLevel,
		questUpdatePlayerLevel,
		nil,
	)
	logic_quest.RegisterProgressHandler(public_protocol_config.DQuestConditionProgress_EnProgressParamID_ItemHas,
		questInitItemHas,
		questUpdateItemHas,
		questprogressKeyIndexItemHas,
	)
}

func checkRuleUserLoginChannel(m logic_condition.UserConditionManager, ctx cd.RpcContext,
	rule public_protocol_common.Readonly_DConditionRule, runtime *logic_condition.RuleCheckerRuntime,
) cd.RpcResult {
	loginChannel := uint64(m.GetOwner().GetAccountInfo().GetChannelId())

	if rule.GetLoginChannel().GetValues().Len() == 0 {
		return cd.CreateRpcResultOk()
	}

	for _, v := range rule.GetLoginChannel().GetValues().All() {
		if loginChannel == v {
			return cd.CreateRpcResultOk()
		}
	}

	// 错误码: 登入平台不满足要求
	return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_LOGIN_INVALID_PLATFORM)
}

func checkRuleUserSystemPlatform(m logic_condition.UserConditionManager, ctx cd.RpcContext,
	rule public_protocol_common.Readonly_DConditionRule, runtime *logic_condition.RuleCheckerRuntime,
) cd.RpcResult {
	loginChannel := uint64(m.GetOwner().GetClientInfo().GetSystemId())

	if rule.GetSystemPlatform().GetValues().Len() == 0 {
		return cd.CreateRpcResultOk()
	}

	for _, v := range rule.GetSystemPlatform().GetValues().All() {
		if loginChannel == v {
			return cd.CreateRpcResultOk()
		}
	}

	// 错误码: 登入平台不满足要求
	return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_LOGIN_INVALID_CHANNEL)
}

func checkRuleUserLevelDynamic(m logic_condition.UserConditionManager, ctx cd.RpcContext,
	rule public_protocol_common.Readonly_DConditionRule, runtime *logic_condition.RuleCheckerRuntime,
) cd.RpcResult {
	if rule.GetUserLevel().GetLeft() <= 1 {
		return cd.CreateRpcResultOk()
	}

	mgr := data.UserGetModuleManager[logic_user.UserBasicManager](m.GetOwner())
	if mgr == nil {
		return cd.CreateRpcResultError(fmt.Errorf("can not get UserBasicManager"), public_protocol_pbdesc.EnErrorCode_EN_ERR_SYSTEM)
	}

	userLevel := mgr.GetUserLevel()
	if int64(userLevel) < rule.GetUserLevel().GetLeft() {
		// 错误码: 最小等级不满足要求
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_USER_MIN_LEVEL_LIMIT)
	}

	return cd.CreateRpcResultOk()
}

func checkRuleUserLevelStatic(m logic_condition.UserConditionManager, ctx cd.RpcContext,
	rule public_protocol_common.Readonly_DConditionRule, runtime *logic_condition.RuleCheckerRuntime,
) cd.RpcResult {
	if rule.GetUserLevel().GetRight() <= 0 {
		return cd.CreateRpcResultOk()
	}

	mgr := data.UserGetModuleManager[logic_user.UserBasicManager](m.GetOwner())
	if mgr == nil {
		return cd.CreateRpcResultError(fmt.Errorf("can not get UserBasicManager"), public_protocol_pbdesc.EnErrorCode_EN_ERR_SYSTEM)
	}

	userLevel := mgr.GetUserLevel()
	if int64(userLevel) > rule.GetUserLevel().GetRight() {
		// 错误码: 最大等级不满足要求
		return cd.CreateRpcResultError(nil, public_protocol_pbdesc.EnErrorCode_EN_ERR_USER_MAX_LEVEL_LIMIT)
	}

	return cd.CreateRpcResultOk()
}

func questInitPlayerLevel(ctx cd.RpcContext,
	_progressCfg public_protocol_config.Readonly_DQuestConditionProgress,
	questData *public_protocol_pbdesc.DUserQuestProgressData,
	user *data.User,
) cd.RpcResult {
	userBasicMgr := data.UserGetModuleManager[logic_user.UserBasicManager](user)
	if userBasicMgr == nil {
		return cd.CreateRpcResultError(fmt.Errorf("can not get UserBasicManager"), public_protocol_pbdesc.EnErrorCode_EN_ERR_SYSTEM)
	}

	if questData != nil {
		questData.Value = int64(userBasicMgr.GetUserLevel())
	}

	return cd.CreateRpcResultOk()
}

func questUpdatePlayerLevel(ctx cd.RpcContext,
	params *private_protocol_pbdesc.QuestTriggerParams,
	_progressCfg public_protocol_config.Readonly_DQuestConditionProgress,
	questData *public_protocol_pbdesc.DUserQuestProgressData,
) cd.RpcResult {
	if questData == nil {
		return cd.CreateRpcResultOk()
	}
	if questData != nil {
		questData.Value = params.GetPlayerLevel().GetCurLevel()
	}

	return cd.CreateRpcResultOk()
}

func questInitItemHas(ctx cd.RpcContext,
	progressCfg public_protocol_config.Readonly_DQuestConditionProgress,
	questData *public_protocol_pbdesc.DUserQuestProgressData,
	user *data.User,
) cd.RpcResult {
	if questData == nil || user == nil {
		return cd.CreateRpcResultOk()
	}
	stattistics := user.GetItemTypeStatistics(ctx, progressCfg.GetItemHas())
	if stattistics == nil {
		return cd.CreateRpcResultOk()
	}
	questData.Value = stattistics.TotalCount
	return cd.CreateRpcResultOk()
}

func questUpdateItemHas(ctx cd.RpcContext,
	params *private_protocol_pbdesc.QuestTriggerParams,
	_progressCfg public_protocol_config.Readonly_DQuestConditionProgress,
	questData *public_protocol_pbdesc.DUserQuestProgressData,
) cd.RpcResult {
	if questData == nil {
		return cd.CreateRpcResultOk()
	}
	questData.Value += params.GetHasItem().GetValue()
	return cd.CreateRpcResultOk()
}

func questprogressKeyIndexItemHas(_ cd.RpcContext, progressType int32, params *private_protocol_pbdesc.QuestTriggerParams) logic_quest.UserQuestProgressIndexParams {
	return logic_quest.UserQuestProgressIndexParams{
		ParamsOne: params.GetHasItem().GetKey(),
	}
}
