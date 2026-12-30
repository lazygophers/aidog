package notify

// Vocabularies of fields that stay plain strings here; tools/tsgen turns them into TS unions.

// Channel 动作渠道。
type Channel string

// Channel values, in the order of the TypeScript union.
const (
	ChannelPopup    Channel = "popup"
	ChannelInbox    Channel = "inbox"
	ChannelSound    Channel = "sound"
	ChannelTts      Channel = "tts"
	ChannelWebhook  Channel = "webhook"
	ChannelTelegram Channel = "telegram"
	ChannelBark     Channel = "bark"
	ChannelDiscord  Channel = "discord"
	ChannelSlack    Channel = "slack"
	ChannelEmail    Channel = "email"
	ChannelFeishu   Channel = "feishu"
)

// NotifType 通知类型。
type NotifType string

// NotifType values, in the order of the TypeScript union.
const (
	NotifTypeTaskComplete NotifType = "task_complete"
	NotifTypeWaitingInput NotifType = "waiting_input"
	NotifTypeError        NotifType = "error"
)

// NotifForm 呈现形态。
type NotifForm string

// NotifForm values, in the order of the TypeScript union.
const (
	FormPopupOnly NotifForm = "popup_only"
	FormInboxOnly NotifForm = "inbox_only"
	FormSoundOnly NotifForm = "sound_only"
	FormFull      NotifForm = "full"
)

// TtsBackend TTS 后端。
type TtsBackend string

// TtsBackend values, in the order of the TypeScript union.
const (
	TTSCrossPlatform TtsBackend = "cross_platform"
	TTSMacSay        TtsBackend = "mac_say"
)
