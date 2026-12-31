package fluxer

// General codes for APIError.Code and ErrorCode. Field errors have their own codes in
// FieldError.Code.
const (
	CodeAccessDenied                  = "ACCESS_DENIED"
	CodeForbidden                     = "FORBIDDEN"
	CodeMissingAccess                 = "MISSING_ACCESS"
	CodeMissingACL                    = "MISSING_ACL"
	CodeMissingOAuthScope             = "MISSING_OAUTH_SCOPE"
	CodeMissingPermissions            = "MISSING_PERMISSIONS"
	CodeNotFound                      = "NOT_FOUND"
	CodeInvalidFormBody               = "INVALID_FORM_BODY"
	CodeValidationError               = "VALIDATION_ERROR"
	CodeInvalidToken                  = "INVALID_TOKEN"
	CodeUnauthorized                  = "UNAUTHORIZED"
	CodeRateLimited                   = "RATE_LIMITED"
	CodeSlowmodeRateLimited           = "SLOWMODE_RATE_LIMITED"
	CodeResourceLocked                = "RESOURCE_LOCKED"
	CodeFeatureTemporarilyDisabled    = "FEATURE_TEMPORARILY_DISABLED"
	CodeFeatureNotAvailableSelfHosted = "FEATURE_NOT_AVAILABLE_SELF_HOSTED"
	CodeSearchIndexNotReady           = "SEARCH_INDEX_NOT_READY"
	CodeServiceUnavailable            = "SERVICE_UNAVAILABLE"
	CodeInternalServerError           = "INTERNAL_SERVER_ERROR"
	CodeGlobalIPBanned                = "GLOBAL_IP_BANNED"
	CodeGlobalIPTemporarilyBanned     = "GLOBAL_IP_TEMPORARILY_BANNED"
	CodeTwoFactorRequired             = "TWO_FACTOR_REQUIRED"
)

// Errors for things that do not exist or that the bot cannot see.
const (
	CodeUnknownApplication     = "UNKNOWN_APPLICATION"
	CodeUnknownBan             = "UNKNOWN_BAN"
	CodeUnknownChannel         = "UNKNOWN_CHANNEL"
	CodeUnknownEmoji           = "UNKNOWN_EMOJI"
	CodeUnknownForumTag        = "UNKNOWN_FORUM_TAG"
	CodeUnknownGuild           = "UNKNOWN_GUILD"
	CodeUnknownInvite          = "UNKNOWN_INVITE"
	CodeUnknownMember          = "UNKNOWN_MEMBER"
	CodeUnknownMessage         = "UNKNOWN_MESSAGE"
	CodeUnknownPollAnswer      = "UNKNOWN_POLL_ANSWER"
	CodeUnknownRole            = "UNKNOWN_ROLE"
	CodeUnknownSoundboardSound = "UNKNOWN_SOUNDBOARD_SOUND"
	CodeUnknownStageInstance   = "UNKNOWN_STAGE_INSTANCE"
	CodeUnknownSticker         = "UNKNOWN_STICKER"
	CodeUnknownThreadMember    = "UNKNOWN_THREAD_MEMBER"
	CodeUnknownUser            = "UNKNOWN_USER"
	CodeUnknownVoiceRegion     = "UNKNOWN_VOICE_REGION"
	CodeUnknownVoiceState      = "UNKNOWN_VOICE_STATE"
	CodeUnknownWebhook         = "UNKNOWN_WEBHOOK"
)

// Errors when sending, editing and publishing messages.
const (
	CodeCannotSendEmptyMessage             = "CANNOT_SEND_EMPTY_MESSAGE"
	CodeCannotSendMessagesInNonTextChannel = "CANNOT_SEND_MESSAGES_IN_NON_TEXT_CHANNEL"
	CodeCannotSendMessagesToUser           = "CANNOT_SEND_MESSAGES_TO_USER"
	CodeCannotEditOtherUserMessage         = "CANNOT_EDIT_OTHER_USER_MESSAGE"
	CodeCannotExecuteOnDM                  = "CANNOT_EXECUTE_ON_DM"
	CodeCommunicationDisabled              = "COMMUNICATION_DISABLED"
	CodeContentBlocked                     = "CONTENT_BLOCKED"
	CodeExplicitContentCannotBeSent        = "EXPLICIT_CONTENT_CANNOT_BE_SENT"
	CodeNSFWContentAgeRestricted           = "NSFW_CONTENT_AGE_RESTRICTED"
	CodeFileSizeTooLarge                   = "FILE_SIZE_TOO_LARGE"
	CodeDirectMessagesDisabled             = "DIRECT_MESSAGES_DISABLED"
	CodeCommunityMemberDMsDisabled         = "COMMUNITY_MEMBER_DMS_DISABLED"
	CodeAnnouncementChannelRequired        = "ANNOUNCEMENT_CHANNEL_REQUIRED"
	CodeMessageAlreadyCrossposted          = "MESSAGE_ALREADY_CROSSPOSTED"
	CodeMessageNotCrosspostable            = "MESSAGE_NOT_CROSSPOSTABLE"
	CodeMessageCrosspostRateLimited        = "MESSAGE_CROSSPOST_RATE_LIMITED"
	CodePublishedMessageEditRateLimited    = "PUBLISHED_MESSAGE_EDIT_RATE_LIMITED"
	CodeWebhookForumTargetConflict         = "WEBHOOK_FORUM_TARGET_CONFLICT"
	CodeWebhookForumTargetRequired         = "WEBHOOK_FORUM_TARGET_REQUIRED"
	CodeWebhookServiceForumUnsupported     = "WEBHOOK_SERVICE_FORUM_UNSUPPORTED"
	CodeWebhookThreadNameRequiresForum     = "WEBHOOK_THREAD_NAME_REQUIRES_FORUM"
)

// Errors of polls.
const (
	CodeBotsCannotVote          = "BOTS_CANNOT_VOTE"
	CodeCannotEditPollMessage   = "CANNOT_EDIT_POLL_MESSAGE"
	CodeCannotEndOtherUsersPoll = "CANNOT_END_OTHER_USERS_POLL"
	CodeCannotForwardPoll       = "CANNOT_FORWARD_POLL"
	CodeCannotSendPollInChannel = "CANNOT_SEND_POLL_IN_CHANNEL"
	CodeNotAPollMessage         = "NOT_A_POLL_MESSAGE"
	CodePollExpired             = "POLL_EXPIRED"
)

// Errors of channels and threads.
const (
	CodeCannotChangeChannelType           = "CANNOT_CHANGE_CHANNEL_TYPE"
	CodeChannelAlreadyFollowed            = "CHANNEL_ALREADY_FOLLOWED"
	CodeChannelHasFollowedChannels        = "CHANNEL_HAS_FOLLOWED_CHANNELS"
	CodeChannelHasThreads                 = "CHANNEL_HAS_THREADS"
	CodeChannelTypeConversionNotSupported = "CHANNEL_TYPE_CONVERSION_NOT_SUPPORTED"
	CodeInvalidChannelType                = "INVALID_CHANNEL_TYPE"
	CodeInvalidFollowTargetChannel        = "INVALID_FOLLOW_TARGET_CHANNEL"
	CodeForumTagNamesMustBeUnique         = "FORUM_TAG_NAMES_MUST_BE_UNIQUE"
	CodeForumTagRequired                  = "FORUM_TAG_REQUIRED"
	CodeNoTagsAvailableToNonModerators    = "NO_TAGS_AVAILABLE_TO_NON_MODERATORS"
	CodeThreadAlreadyCreatedForMessage    = "THREAD_ALREADY_CREATED_FOR_MESSAGE"
	CodeThreadArchived                    = "THREAD_ARCHIVED"
	CodeThreadLocked                      = "THREAD_LOCKED"
)

// Errors of guilds, members, roles and invites.
const (
	CodeCannotTransferOwnershipToBot    = "CANNOT_TRANSFER_OWNERSHIP_TO_BOT"
	CodeInvitesDisabled                 = "INVITES_DISABLED"
	CodeManagedRoleCannotBeAssigned     = "MANAGED_ROLE_CANNOT_BE_ASSIGNED"
	CodeManagedRoleCannotBeDeleted      = "MANAGED_ROLE_CANNOT_BE_DELETED"
	CodeSelfAssignableRolesUnavailable  = "SELF_ASSIGNABLE_ROLES_UNAVAILABLE"
	CodeTemporaryInviteRequiresPresence = "TEMPORARY_INVITE_REQUIRES_PRESENCE"
	CodeUserBannedFromGuild             = "USER_BANNED_FROM_GUILD"
	CodeUserIPBannedFromGuild           = "USER_IP_BANNED_FROM_GUILD"
	CodeUserOwnsGuilds                  = "USER_OWNS_GUILDS"
)

// Errors when a limit is reached.
const (
	CodeMaxActiveThreads         = "MAX_ACTIVE_THREADS"
	CodeMaxCategoryChannels      = "MAX_CATEGORY_CHANNELS"
	CodeMaxEmojis                = "MAX_EMOJIS"
	CodeMaxForumTags             = "MAX_FORUM_TAGS"
	CodeMaxGroupDMs              = "MAX_GROUP_DMS"
	CodeMaxGroupDMRecipients     = "MAX_GROUP_DM_RECIPIENTS"
	CodeMaxGuildChannels         = "MAX_GUILD_CHANNELS"
	CodeMaxGuildMembers          = "MAX_GUILD_MEMBERS"
	CodeMaxGuildRoles            = "MAX_GUILD_ROLES"
	CodeMaxGuildSoundboardSounds = "MAX_GUILD_SOUNDBOARD_SOUNDS"
	CodeMaxInvites               = "MAX_INVITES"
	CodeMaxPinnedThreadsInForum  = "MAX_PINNED_THREADS_IN_FORUM"
	CodeMaxReactions             = "MAX_REACTIONS"
	CodeMaxSelfAssignedRoles     = "MAX_SELF_ASSIGNED_ROLES"
	CodeMaxStickers              = "MAX_STICKERS"
	CodeMaxThreadMembers         = "MAX_THREAD_MEMBERS"
	CodeMaxWebhooksPerChannel    = "MAX_WEBHOOKS_PER_CHANNEL"
	CodeMaxWebhooksPerGuild      = "MAX_WEBHOOKS_PER_GUILD"
)

// Errors of voice channels and stages.
const (
	CodeChannelMustBeStage             = "CHANNEL_MUST_BE_STAGE"
	CodeRequestToSpeakTimestampInvalid = "REQUEST_TO_SPEAK_TIMESTAMP_INVALID"
	CodeStageAlreadyOpen               = "STAGE_ALREADY_OPEN"
	CodeStageChannelsUnavailable       = "STAGE_CHANNELS_UNAVAILABLE"
	CodeStageFull                      = "STAGE_FULL"
	CodeStagePrivacyLevelUnsupported   = "STAGE_PRIVACY_LEVEL_UNSUPPORTED"
	CodeStageRequestQueueFull          = "STAGE_REQUEST_QUEUE_FULL"
	CodeStageSpeakersFull              = "STAGE_SPEAKERS_FULL"
	CodeStageUnavailable               = "STAGE_UNAVAILABLE"
	CodeUserNotInStage                 = "USER_NOT_IN_STAGE"
	CodeUserNotInVoice                 = "USER_NOT_IN_VOICE"
)

// Errors of discovery.
const (
	CodeDiscoveryAlreadyApplied             = "DISCOVERY_ALREADY_APPLIED"
	CodeDiscoveryApplicationAlreadyReviewed = "DISCOVERY_APPLICATION_ALREADY_REVIEWED"
	CodeDiscoveryApplicationNotFound        = "DISCOVERY_APPLICATION_NOT_FOUND"
	CodeDiscoveryApplicationsPaused         = "DISCOVERY_APPLICATIONS_PAUSED"
	CodeDiscoveryDisabled                   = "DISCOVERY_DISABLED"
	CodeDiscoveryInsufficientMembers        = "DISCOVERY_INSUFFICIENT_MEMBERS"
	CodeDiscoveryNotDiscoverable            = "DISCOVERY_NOT_DISCOVERABLE"
)
