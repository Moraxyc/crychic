// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"bytes"
	"maps"
	"slices"
	"time"

	"github.com/liustack/sqlite/search"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/connstate"
	"crychic/internal/msc"
)

// IdentityServerMode distinguishes unset, explicitly disabled (base_url: null),
// and explicitly configured identity server account data.
type IdentityServerMode uint8

const (
	IdentityServerUnset IdentityServerMode = iota
	IdentityServerDisabled
	IdentityServerConfigured
)

// IdentityServerState holds the user's m.identity_server preference and any
// homeserver-suggested URL from .well-known/matrix/client.
type IdentityServerState struct {
	Mode         IdentityServerMode
	BaseURL      string
	SuggestedURL string
}

// PresenceState represents a Matrix user's reported presence.
type PresenceState uint8

const (
	PresenceUnknown PresenceState = iota
	PresenceOffline
	PresenceUnavailable // idle / away
	PresenceOnline
)

// SpaceKind distinguishes special virtual spaces on the left rail from Matrix spaces.
type SpaceKind uint8

const (
	SpaceHome SpaceKind = iota
	SpaceDMs
	SpaceMatrix
)

// Space represents an entry on the far-left Space Rail.
// Kept strictly comparable so reactive lists only update changed spaces.
type Space struct {
	ID         id.RoomID
	Kind       SpaceKind
	Name       string
	Abbr       string
	AvatarMXC  id.ContentURIString
	HasUnread  bool
	ColorIndex int
}

// SpaceChildRoom describes a child room returned by a Matrix space hierarchy
// query, used to surface unjoined rooms under a space in the sidebar.
type SpaceChildRoom struct {
	ID               id.RoomID
	CanonicalAlias   id.RoomAlias
	Name             string
	Abbr             string
	Topic            string
	AvatarMXC        id.ContentURIString
	NumJoinedMembers int
	IsSpace          bool
	JoinRule         event.JoinRule
	Encryption       id.Algorithm
	RoomVersion      string
	ColorIndex       int
	Via              []string
	// Membership is the user's own membership, when the room summary gives it.
	Membership event.Membership
	// WorldReadable reports that anyone may read the room's history without
	// joining. WorldReadableKnown is false when no summary said either way.
	WorldReadable      bool
	WorldReadableKnown bool
}

// RoomNotifyLevel is a room's notification setting, kept in the account's push rules.
type RoomNotifyLevel uint8

const (
	RoomNotifyDefault RoomNotifyLevel = iota
	RoomNotifyAll
	RoomNotifyMentions
	RoomNotifyMute
)

// RoomBridge names the network a room is bridged from.
type RoomBridge struct {
	Network   string
	AvatarMXC id.ContentURIString
}

// Room holds the view state for a Matrix room or DM.
type Room struct {
	ID             id.RoomID
	CanonicalAlias id.RoomAlias
	Name           string
	Abbr           string
	Topic          string
	TopicHTML      string
	AvatarMXC      id.ContentURIString
	DMUserID       id.UserID
	IsSpace        bool
	IsPolicy       bool
	IsEncrypted    bool
	// Tags holds the room's m.tag tags. Replace the map rather than writing
	// into it, because room copies share it.
	Tags        event.Tags
	NotifyLevel RoomNotifyLevel
	// Bridge is the network the room is bridged from, zero when it is not.
	Bridge           RoomBridge
	UnreadMessages   int
	UnreadNotifs     int
	UnreadHighlights int
	// UnreadMentions counts unread messages that directly mention or reply to
	// the user, independent of notification rules.
	UnreadMentions int
	// UnreadMainMessages is the part of UnreadMessages in the main timeline.
	UnreadMainMessages int
	// UnreadLowerBound means the read position is older than the stored
	// history, so the counts only cover stored events and there may be more.
	UnreadLowerBound bool
	MarkedUnread     bool
	SortingTimestamp time.Time
	Preview          MessagePreview
	MemberCount      int
	ColorIndex       int
	HistoryStart     HistoryStart
	LoadingOlder     bool
	// SpaceOrder is the space's valid MSC3230 order when HasSpaceOrder is set.
	SpaceOrder    string
	HasSpaceOrder bool
}

// IsDirect reports whether r is a two-person private message room: tagged in
// m.direct (DMUserID != ""), not a server notices room, and containing at most
// two people (MemberCount == 0 before the summary loads).
func (r Room) IsDirect() bool {
	return r.DMUserID != "" && !r.IsServerNotice() && r.MemberCount <= 2
}

// IsUnread reports whether the room shows as unread: it has unread messages
// or notifications, or the user marked it unread.
func (r *Room) IsUnread() bool {
	return r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.UnreadMentions > 0 || r.MarkedUnread
}

func (r Room) HasTag(tag event.RoomTag) bool {
	_, ok := r.Tags[tag]
	return ok
}

func (r Room) IsFavourite() bool    { return r.HasTag(event.RoomTagFavourite) }
func (r Room) IsLowPriority() bool  { return r.HasTag(event.RoomTagLowPriority) }
func (r Room) IsServerNotice() bool { return r.HasTag(event.RoomTagServerNotice) }

func (r Room) hasUserTag() bool {
	for tag := range r.Tags {
		if tag.IsUserDefined() {
			return true
		}
	}
	return false
}

// ExclusiveTag returns the tag that adding tag removes: favourite and low
// priority exclude each other.
func ExclusiveTag(tag event.RoomTag) (event.RoomTag, bool) {
	switch tag {
	case event.RoomTagFavourite:
		return event.RoomTagLowPriority, true
	case event.RoomTagLowPriority:
		return event.RoomTagFavourite, true
	}
	return "", false
}

// SetTag adds or removes tag. Adding it removes its exclusive tag.
func (r *Room) SetTag(tag event.RoomTag, meta event.TagMetadata, on bool) {
	tags := maps.Clone(r.Tags)
	if on {
		if tags == nil {
			tags = event.Tags{}
		}
		tags[tag] = meta
		if ex, ok := ExclusiveTag(tag); ok {
			delete(tags, ex)
		}
	} else {
		delete(tags, tag)
	}
	r.Tags = tags
}

// SetMarkedUnread sets the marked unread flag. Clearing it marks the whole
// room read, so the unread counts reset too.
func (r *Room) SetMarkedUnread(on bool) {
	r.MarkedUnread = on
	if !on {
		r.UnreadMessages = 0
		r.UnreadNotifs = 0
		r.UnreadHighlights = 0
		r.UnreadMentions = 0
		r.UnreadMainMessages = 0
		r.UnreadLowerBound = false
	}
}

// HistoryStart says whether older messages exist before the earliest loaded
// message of a timeline. Only paginating from that message settles it: hicli
// marks server history complete while its local database still holds events
// the timeline has not loaded.
type HistoryStart uint8

const (
	// HistoryUnknown means nothing has paginated from the earliest loaded message yet.
	HistoryUnknown HistoryStart = iota
	HistoryMore
	HistoryReached
)

// FocusedTimeline holds a detached message window centered on a jumped-to
// event (loaded via /context and extended with manual pagination). Live sync
// updates Store.Timelines independently until the user returns to live.
type FocusedTimeline struct {
	Session       uint64
	TargetEventID id.EventID
	Messages      []*Message
	StartToken    string
	EndToken      string
	HistoryStart  HistoryStart
	HistoryEnd    HistoryStart
	LoadingOlder  bool
	LoadingNewer  bool
	Rev           uint64
}

// ThreadTimeline is a room's open thread: its root, when loaded, followed by
// its replies in chronological order.
type ThreadTimeline struct {
	Session      uint64
	RootID       id.EventID
	Messages     []*Message
	NextBatch    string
	HistoryStart HistoryStart
	LoadingOlder bool
	Rev          uint64
}

// Invite is a pending room invitation. Room fields come from the invite's
// stripped state, which the inviting server supplies and nobody verifies.
type Invite struct {
	RoomID           id.RoomID
	Name             string
	Abbr             string
	CanonicalAlias   id.RoomAlias
	Topic            string
	AvatarMXC        id.ContentURIString
	ColorIndex       int
	IsSpace          bool
	IsPolicy         bool
	IsDirect         bool
	IsEncrypted      bool
	Inviter          id.UserID
	InviterName      string
	InviterAvatarMXC id.ContentURIString
	Reason           string
	ReceivedAt       time.Time
}

// Reaction aggregates an emoji reaction on a message.
type Reaction struct {
	Key        string
	Count      int
	Reacted    bool
	OwnEventID id.EventID
}

// CustomEmoji represents a single custom emoji or sticker from an MSC2545 image pack.
type CustomEmoji struct {
	Shortcode string
	Body      string
	URL       id.ContentURIString
	MIME      string
	Width     int
	Height    int
	Size      int64
	Order     int
	HasOrder  bool
	ImageInfo string // original image info, including unrecognized metadata
}

// CustomEmojiPack represents a Matrix MSC2545 custom emoji pack.
type CustomEmojiPack struct {
	ID        string
	Name      string
	AvatarMXC id.ContentURIString
	RoomID    id.RoomID // non-empty for room state packs
	StateKey  string    // state_key for room state packs
	RoomName  string    // display name of RoomID, for telling same-named packs apart
	Emojis    []CustomEmoji
}

// PreviewKind classifies a message preview so the UI can localize media,
// redaction, decryption, emote, and status placeholders without pre-composed
// English text in the data layer.
type PreviewKind uint8

const (
	PreviewNone PreviewKind = iota
	PreviewText
	PreviewStatus
	PreviewRedacted
	PreviewDecryptionError
	PreviewSticker
	PreviewImage
	PreviewVideo
	PreviewAudio
	PreviewFile
	PreviewEmote
	PreviewMessage
	PreviewLoadingPinned
	PreviewIgnored
	PreviewLocation
	PreviewGallery
	PreviewUnsupported
	PreviewPoll
	PreviewUnrenderable
	PreviewVoice
)

// MessagePreview holds the structured summary of a message for sidebar room
// rows, pinned message bars, and system notifications.
type MessagePreview struct {
	Kind           PreviewKind
	SenderSelf     bool
	SenderName     string // empty for DM or status previews; raw display name otherwise
	EmoteActorName string // actor name for m.emote previews (when SenderSelf is false)
	Text           string // plain text body, filename, or emote body
	Status         *Message
	// Forwarded marks a preview of an MSC4553 forward. Its emote is the
	// original sender's: EmoteActorName, or a generic actor when empty.
	Forwarded bool
}

// HasContent reports whether the preview represents a non-empty summary.
func (p MessagePreview) HasContent() bool {
	switch p.Kind {
	case PreviewNone:
		return false
	case PreviewText, PreviewEmote:
		return p.Text != ""
	case PreviewStatus:
		return p.Status != nil
	default:
		return true
	}
}

// ReplyRef summarizes the message being replied to.
type ReplyRef struct {
	EventID         id.EventID
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	Snippet         string
	MsgType         string
	IsSticker       bool
	IsIgnored       bool
	IsRedacted      bool
	UnsupportedType string
	// Unrenderable marks a target whose text shows nothing (Message.Unrenderable).
	Unrenderable bool
	ColorIndex   int
	Resolved     bool
}

// UnreadCounts are the unread events of a timeline: all of them, those that
// notify, and those that highlight.
type UnreadCounts struct {
	Messages      int
	Notifications int
	Highlights    int
	Mentions      int
}

// Add returns the sum of c and o.
func (c UnreadCounts) Add(o UnreadCounts) UnreadCounts {
	return UnreadCounts{
		Messages:      c.Messages + o.Messages,
		Notifications: c.Notifications + o.Notifications,
		Highlights:    c.Highlights + o.Highlights,
		Mentions:      c.Mentions + o.Mentions,
	}
}

// UnreadMention identifies an unread message in a room that mentions, replies
// to, or highlights the user (matching the room list's @ indicator).
type UnreadMention struct {
	EventID         id.EventID
	ThreadRoot      id.EventID
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	SenderColorIdx  int
	Timestamp       time.Time
}

// ThreadSummary aggregates the known replies of a thread root.
type ThreadSummary struct {
	Count int
	// Participated is true when the user sent the root or any reply.
	Participated bool
	Latest       ReplyRef
	LatestAt     time.Time
}

// EditRef identifies the message currently being edited in the composer.
type EditRef struct {
	EventID  id.EventID
	RoomID   id.RoomID
	OrigBody string
	// MediaName is the filename or attachment name shown when editing a media
	// caption that has no text yet.
	MediaName string
	// IsMediaCaption marks an edit of a media message's caption, where an empty
	// draft removes the caption or leaves an uncaptioned message unchanged.
	IsMediaCaption bool
}

// PinnedMessage represents a pinned event in a room's m.room.pinned_events list.
type PinnedMessage struct {
	EventID    id.EventID
	Sender     id.UserID
	SenderName string
	Snippet    string
	Preview    MessagePreview
	Timestamp  time.Time
	Resolved   bool
	// Body and ServerNotice describe a pinned m.server_notice message, which
	// the server notices room shows as an active notice.
	Body         string
	ServerNotice *ServerNotice
}

// Receipt represents a user's latest read receipt on an event.
type Receipt struct {
	UserID     id.UserID
	EventID    id.EventID
	Timestamp  time.Time
	Display    string
	Abbr       string
	AvatarMXC  id.ContentURIString
	ColorIndex int
}

// ReadPosition records the user's last read message and optional scrolled-up
// viewport anchor in a room.
type ReadPosition struct {
	EventID            id.EventID
	Timestamp          time.Time
	ScrollAnchorID     id.EventID // non-empty when the user left the room scrolled up
	ScrollAnchorOffset float32    // sub-row pixel offset past top of ScrollAnchorID
}

func IsGalleryType(msgType string) bool {
	return slices.Contains(msc.Gallery.Reads(), msgType)
}

// MediaItem is one attachment. Gallery items share the enclosing message's
// identity, relations and preview permissions.
type MediaItem struct {
	Type          event.MessageType
	Body          string
	FormattedBody string
	Filename      string
	MXC           id.ContentURIString
	File          *event.EncryptedFileInfo
	MIME          string
	Width, Height int
	Size          int64
	Animated      *bool
	Duration      time.Duration
	ThumbMXC      id.ContentURIString
	ThumbFile     *event.EncryptedFileInfo
	ThumbMIME     string
}

// EventRowID and TimelineRowID are opaque monotonic local row identifiers
// assigned by the Matrix storage engine.
type EventRowID int64

type TimelineRowID int64

// PerMessageProfile is the MSC4144 profile a message overrides its sender's
// account with.
type PerMessageProfile struct {
	ID          string
	DisplayName string
	// AvatarSet records whether avatar_url was present. An empty avatar_url
	// clears the avatar instead of falling back.
	AvatarSet   bool
	AvatarMXC   id.ContentURIString
	HasFallback bool
}

type TrustWarning uint8

const (
	NoTrustWarning TrustWarning = iota
	UnverifiedSenderDevice
	UnconfirmedAuthenticity
)

// Message represents a single timeline item in a room.
type Message struct {
	EventID           id.EventID
	RowID             EventRowID
	TimelineRowID     TimelineRowID
	TransactionID     string
	RoomID            id.RoomID
	Sender            id.UserID
	SenderName        string
	SenderAbbr        string
	SenderAvatarMXC   id.ContentURIString
	PerMessageProfile *PerMessageProfile
	SenderColorIdx    int
	Timestamp         time.Time
	Body              string
	FormattedBody     string
	MsgType           string
	Gallery           []MediaItem
	MediaMXC          id.ContentURIString
	MediaMime         string
	MediaFilename     string
	MediaWidth        int
	MediaHeight       int
	MediaSize         int64
	MediaFile         *event.EncryptedFileInfo
	// MediaAnimated is info.is_animated; nil when the sender left it unset.
	MediaAnimated *bool
	Location      *Location
	// Poll is set on an MSC3381 poll. It is replaced, never changed, when
	// votes arrive.
	Poll        *Poll
	LinkPreview *LinkPreview
	// PreviewURL is the link the homeserver may preview when the sender
	// bundled no LinkPreview.
	PreviewURL string
	// MediaThumbMXC, MediaThumbFile and MediaThumbMime name the thumbnail
	// a video carries, when it has one.
	MediaThumbMXC  id.ContentURIString
	MediaThumbFile *event.EncryptedFileInfo
	MediaThumbMime string
	MediaDuration  time.Duration
	// IsVoice marks an m.audio message as a voice message (MSC3245).
	IsVoice bool
	// MediaWaveform is an audio message's MSC1767 waveform, in the
	// sender's scale; nil when it sent none.
	MediaWaveform []int
	ServerNotice  *ServerNotice
	IsSticker     bool
	// Forward is set when the message is an MSC4553 forward.
	Forward *Forward
	ReplyTo *ReplyRef
	// ThreadRoot is the thread root this event belongs to (m.thread relation).
	ThreadRoot       id.EventID
	Reactions        []Reaction
	Receipts         []Receipt
	IsEdited         bool
	EditedAt         time.Time
	IsIgnored        bool
	IsRedacted       bool
	RedactedBySender id.UserID
	RedactedByName   string
	RedactedReason   string
	UnsupportedType  string
	// Unrenderable marks a text, notice or emote whose content shows
	// nothing in the timeline, such as HTML holding only an image from
	// outside Matrix. It shows as a placeholder instead.
	Unrenderable bool
	IsPending    bool
	SendError    string
	// SendAborted marks a failed send whose request the user aborted, so the
	// homeserver may still have received it.
	SendAborted     bool
	DecryptionError string
	MegolmSessionID id.SessionID
	// SenderTrustWarning distinguishes device trust from missing provenance.
	SenderTrustWarning TrustWarning
	KeySharedBy        id.UserID
	IsStatus           bool
	StatusKind         StatusKind
	StatusTarget       id.UserID
	StatusTargetName   string
	StatusValue        string
	StatusPrevValue    string
	StatusReason       string
	// ServerACLChange and PowerLevelChange hold the structured change of the
	// matching state events; nil for every other status.
	ServerACLChange  *ServerACLChange
	PowerLevelChange *PowerLevelChange
	// PolicyRule is the rule of a StatusPolicyRuleSet or
	// StatusPolicyRuleRemoved status.
	PolicyRule *PolicyRule
}

// Forward is what an MSC4553 forward says about the original message. Each
// field is optional and is the forwarding user's unverified claim.
type Forward struct {
	EventID  id.EventID
	RoomID   id.RoomID
	RoomName string
	Sender   id.UserID
	// SenderName is Sender's display name where a shared room knows it.
	SenderName string
	OriginTS   time.Time
}

// IsVideo reports whether m is a video message with its video still there.
func (m *Message) IsVideo() bool {
	return m != nil && !m.IsRedacted && m.MediaMXC != "" && m.MsgType == string(event.MsgVideo)
}

// SetMedia replaces the single attachment, including its thumbnail.
func (msg *Message) SetMedia(media MediaItem) {
	msg.MediaMXC = media.MXC
	msg.MediaFile = media.File
	msg.MediaFilename = media.Filename
	msg.MediaMime = media.MIME
	msg.MediaWidth = media.Width
	msg.MediaHeight = media.Height
	msg.MediaSize = media.Size
	msg.MediaAnimated = media.Animated
	msg.MediaDuration = media.Duration
	msg.MediaThumbMXC = media.ThumbMXC
	msg.MediaThumbFile = media.ThumbFile
	msg.MediaThumbMime = media.ThumbMIME
}

// AcceptsEdits reports whether m.replace edits apply to m. MSC4553 forwards,
// polls and unsupported placeholder events cannot be edited.
func (m *Message) AcceptsEdits() bool {
	return !m.IsIgnored && !m.IsRedacted && m.Forward == nil && m.Poll == nil && m.UnsupportedType == ""
}

// MarkRedacted applies a redaction by sender (shown as senderName) to m,
// dropping what the redaction removed from the event.
func (m *Message) MarkRedacted(sender id.UserID, senderName, reason string) {
	m.IsRedacted = true
	m.SenderTrustWarning = NoTrustWarning
	m.KeySharedBy = ""
	m.UnsupportedType = ""
	m.Unrenderable = false
	m.IsStatus = false
	m.StatusKind = StatusNone
	m.StatusTarget = ""
	m.StatusTargetName = ""
	m.StatusValue = ""
	m.StatusPrevValue = ""
	m.StatusReason = ""
	m.ServerACLChange = nil
	m.PowerLevelChange = nil
	m.PolicyRule = nil
	m.IsEdited = false
	m.RedactedBySender = sender
	m.RedactedByName = senderName
	m.RedactedReason = reason
	m.Body = ""
	m.FormattedBody = ""
	m.Poll = nil
	m.Gallery = nil
	m.MediaMXC = ""
	m.MediaFile = nil
	m.MediaThumbMXC = ""
	m.MediaThumbFile = nil
	m.IsVoice = false
	m.MediaWaveform = nil
	m.LinkPreview = nil
	m.PreviewURL = ""
	m.Forward = nil
	m.Reactions = nil
}

// Specified server_notice_type and limit_type values.
const (
	ServerNoticeUsageLimitReached = "m.server_notice.usage_limit_reached"
	LimitTypeMonthlyActiveUser    = "monthly_active_user"
)

// ServerNotice holds the fields of an m.server_notice message: Type is
// server_notice_type and AdminContact is a URI.
type ServerNotice struct {
	Type         string
	AdminContact string
	LimitType    string
}

// LinkPreview is a page summary for a URL, bundled by the sender (MSC4095)
// or from the homeserver's preview_url endpoint.
type LinkPreview struct {
	URL         string
	Title       string
	Description string
	SiteName    string
	ImageMXC    id.ContentURIString
	ImageFile   *event.EncryptedFileInfo
	ImageMime   string
	ImageWidth  int
	ImageHeight int
}

// Location is a WGS-84 point from an m.location message.
type Location struct {
	Latitude    float64
	Longitude   float64
	Description string
	// Self marks the sender's own position rather than a dropped pin.
	Self        bool
	ThumbMXC    id.ContentURIString
	ThumbFile   *event.EncryptedFileInfo
	ThumbMime   string
	ThumbWidth  int
	ThumbHeight int
}

// Poll is an MSC3381 poll with the votes counted so far.
type Poll struct {
	Question string
	Answers  []PollAnswer
	// MaxSelections is how many answers one vote may pick, at least 1.
	MaxSelections int
	// Disclosed polls show results while they are open; undisclosed ones
	// only once they end.
	Disclosed bool
	// Stable marks a poll sent with the m.poll.* event types rather than
	// the org.matrix.msc3381.* ones; its votes and end use the same.
	Stable bool
	Ended  bool
	// Voters counts the users whose vote picks at least one answer.
	Voters int
	// Own holds the answer IDs of the logged-in user's vote.
	Own []string
}

// PollAnswer is one answer of a Poll and the votes for it.
type PollAnswer struct {
	ID    string
	Text  string
	Votes int
}

// Voted reports whether the logged-in user's vote picks answerID.
func (p *Poll) Voted(answerID string) bool {
	return p != nil && slices.Contains(p.Own, answerID)
}

// Winning reports whether answerID has the most votes of an ended poll
// with any votes.
func (p *Poll) Winning(answerID string) bool {
	if p == nil || !p.Ended || p.Voters == 0 {
		return false
	}
	top, votes := 0, -1
	for _, a := range p.Answers {
		top = max(top, a.Votes)
		if a.ID == answerID {
			votes = a.Votes
		}
	}
	return votes > 0 && votes == top
}

// StatusKind classifies a Matrix room state or call event shown inline in the timeline.
type StatusKind uint8

const (
	StatusNone StatusKind = iota
	StatusMemberJoined
	StatusMemberLeft
	StatusMemberInvited
	StatusMemberKicked
	StatusMemberBanned
	StatusMemberUnbanned
	StatusMemberInviteWithdrawn
	StatusMemberInviteRejected
	StatusMemberKnocked
	StatusMemberKnockRetracted
	StatusThirdPartyInvite
	StatusThirdPartyInviteRevoked
	StatusDisplayNameSet
	StatusDisplayNameChanged
	StatusDisplayNameRemoved
	StatusRoomCreated
	StatusSpaceCreated
	StatusRoomNameChanged
	StatusRoomNameRemoved
	StatusTopicChanged
	StatusTopicRemoved
	StatusAvatarChanged
	StatusAvatarRemoved
	StatusBannerChanged
	StatusBannerRemoved
	StatusEncryptionEnabled
	StatusJoinRuleUpdated
	StatusJoinRuleChanged
	StatusHistoryVisUpdated
	StatusHistoryVisChanged
	StatusGuestAccessAllowed
	StatusGuestAccessDisallowed
	StatusCanonicalAliasSet
	StatusCanonicalAliasRemoved
	StatusPowerLevelsUpdated
	StatusPinnedEventsUpdated
	StatusRoomUpgraded
	StatusServerACLUpdated
	StatusSpaceChildAdded
	StatusSpaceChildRemoved
	StatusImagePackUpdated
	StatusImagePackRemoved
	StatusGenericUpdated
	StatusCallVoiceInvite
	StatusCallVideoInvite
	StatusCallAnswered
	StatusCallEnded
	StatusCallMissed
	StatusCallConnectionFailed
	StatusCallBusy
	StatusCallFailed
	StatusCallRejected
	// StatusCallsEnabled and StatusCallsDisabled follow the room's call slot.
	StatusCallsEnabled
	StatusCallsDisabled
	// StatusCallStarted is a MatrixRTC call invite.
	StatusCallStarted
	// StatusPolicyServerSet and StatusPolicyServerRemoved follow the room's
	// MSC4284 policy server; StatusValue is the server.
	StatusPolicyServerSet
	StatusPolicyServerRemoved
	// StatusPolicyRuleSet and StatusPolicyRuleRemoved are moderation policy
	// list rules, described by Message.PolicyRule.
	StatusPolicyRuleSet
	StatusPolicyRuleRemoved
	// StatusVerificationRequest asks StatusTarget to verify the sender.
	StatusVerificationRequest
)

// IsJoinLeave reports whether k is a member joining, or leaving on their own.
func (k StatusKind) IsJoinLeave() bool {
	return k == StatusMemberJoined || k == StatusMemberLeft
}

// IsCall reports whether k represents a VoIP call lifecycle event.
func (k StatusKind) IsCall() bool {
	switch k {
	case StatusCallVoiceInvite,
		StatusCallVideoInvite,
		StatusCallAnswered,
		StatusCallEnded,
		StatusCallMissed,
		StatusCallConnectionFailed,
		StatusCallBusy,
		StatusCallFailed,
		StatusCallRejected,
		StatusCallStarted:
		return true
	default:
		return false
	}
}

// IsUserEvent reports whether k is something a user sent, such as a call or a
// verification request, rather than a change to the room.
func (k StatusKind) IsUserEvent() bool {
	return k.IsCall() || k == StatusVerificationRequest
}

// Member represents a room participant in the right sidebar.
type Member struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	PowerLevel  int
	IsCreator   bool
	IsMuted     bool
	ColorIndex  int
}

type SignatureStatus uint8

const (
	SignatureUnknown SignatureStatus = iota
	SignatureMissing
	SignatureValid
)

// MatrixTrustChain contains public keys and locally checked signature relationships.
type MatrixTrustChain struct {
	Loaded                   bool
	MasterKey                id.Ed25519
	FirstMasterKey           id.Ed25519
	SelfSigningKey           id.Ed25519
	DeviceKey                id.Ed25519
	SelfSigningSignature     SignatureStatus
	DeviceSignature          SignatureStatus
	MasterKeyDeviceSignature SignatureStatus
}

func (c MatrixTrustChain) MasterKeyChanged() bool {
	return c.MasterKey != "" && c.FirstMasterKey != "" && c.MasterKey != c.FirstMasterKey
}

func (c MatrixTrustChain) DeviceTrust() id.TrustState {
	switch {
	case !c.Loaded || c.DeviceKey == "":
		return id.TrustStateUnknownDevice
	case c.SelfSigningSignature != SignatureValid || c.DeviceSignature != SignatureValid:
		return id.TrustStateUnset
	case c.MasterKeyDeviceSignature == SignatureValid:
		return id.TrustStateCrossSignedVerified
	case c.MasterKeyChanged():
		return id.TrustStateCrossSignedUntrusted
	default:
		return id.TrustStateCrossSignedTOFU
	}
}

// AccountState summarizes the authenticated Matrix session.
type AccountState struct {
	IsGuest             bool
	Initialized         bool
	LoggedIn            bool
	Verified            bool // Workspace is available, including while restoring a previous session.
	VerificationChecked bool
	HasCrossSigning     bool
	TrustChain          MatrixTrustChain
	HasSSSS             bool
	BlockInvites        bool
	IgnoredUsers        []id.UserID
	MediaPreview        MediaPreviewConfig
	UserID              id.UserID
	DeviceID            id.DeviceID
	HomeserverURL       string
	DisplayName         string
	AvatarMXC           id.ContentURIString
	TimeZone            string
	Bio                 string // Editable source for the account profile.
	BioHTML             string
	// BannerMXC is the account's MSC4427 profile banner.
	BannerMXC id.ContentURIString
	// RecentEmoji lists recently used emoji, most recent first. It may contain
	// values this client does not recognise.
	RecentEmoji []string
	SyncStatus  SyncStatus
	SyncError   string
	SyncFailure connstate.Failure `json:"-"`
	// KeyBackup is the account's room key backup choice shared between
	// clients. It records what the user chose, not what this device does.
	KeyBackup KeyBackupPreference
}

// KeyBackupPreference is a room key backup choice shared between clients
// (MSC4287).
type KeyBackupPreference uint8

const (
	// KeyBackupUnset: no client has recorded a valid choice.
	KeyBackupUnset KeyBackupPreference = iota
	KeyBackupOn
	KeyBackupOff
)

// MediaPreviewValue is one property of a media preview config. The empty
// value means the event leaves the property unset.
type MediaPreviewValue string

const (
	MediaPreviewUnset   MediaPreviewValue = ""
	MediaPreviewOn      MediaPreviewValue = "on"
	MediaPreviewOff     MediaPreviewValue = "off"
	MediaPreviewPrivate MediaPreviewValue = "private"
)

// MediaPreviewConfig holds the properties of one m.media_preview_config
// event, global or room-level, as stored.
type MediaPreviewConfig struct {
	MediaPreviews MediaPreviewValue
	InviteAvatars MediaPreviewValue
}

// VerificationPhase is the step an interactive device verification is in.
type VerificationPhase uint8

const (
	VerificationIdle VerificationPhase = iota
	// VerificationIncoming: another device asked to verify; waiting for the user to accept.
	VerificationIncoming
	// VerificationWaiting: waiting for the other device to accept or to send its emoji.
	VerificationWaiting
	// VerificationShowQR: the other device can scan the QR code shown here.
	VerificationShowQR
	// VerificationScanQR: this device can scan the QR code the other device
	// shows, which cannot scan one.
	VerificationScanQR
	// VerificationScanned: this device scanned the other device's QR code;
	// waiting for the other device to confirm the scan.
	VerificationScanned
	// VerificationConfirmScan: the other device scanned the QR code; the user
	// confirms that it reports success.
	VerificationConfirmScan
	// VerificationCompare: the user compares the emoji (or numbers) on both devices.
	VerificationCompare
	// VerificationConfirmed: the user confirmed a match; waiting for the other device.
	VerificationConfirmed
	// VerificationFinishing: this device was verified and now fetches its keys
	// from the other device.
	VerificationFinishing
	VerificationCancelled
	// VerificationVerified: another user was verified.
	VerificationVerified
)

// SASEmoji is one of the short authentication string emoji with its spec name.
type SASEmoji struct {
	Emoji       string
	Description string
}

// Verification is the single interactive verification shown to the user.
type Verification struct {
	TxnID    id.VerificationTransactionID
	Phase    VerificationPhase
	Incoming bool
	// UserID and RoomID are set when verifying another user, who is asked in
	// that room. They are empty when verifying the user's own devices.
	UserID id.UserID
	RoomID id.RoomID
	// DeviceID and DeviceName identify the other device once it is known.
	DeviceID   id.DeviceID
	DeviceName string
	// QRCode is the payload to show in VerificationShowQR.
	QRCode []byte
	// ScanAvailable is true when this device can scan the other device's QR code.
	ScanAvailable bool
	// EmojiAvailable is false when the other device can only scan the QR code.
	EmojiAvailable bool
	// Emojis is empty when the other device only supports decimals.
	Emojis   []SASEmoji
	Decimals []int
	// CancelKind identifies why verification ended in VerificationCancelled.
	CancelKind VerificationCancelKind
}

// VerificationCancelKind classifies why a device verification was cancelled.
type VerificationCancelKind uint8

const (
	VerifyCancelNone VerificationCancelKind = iota
	VerifyCancelTimeout
	VerifyCancelMismatch
	VerifyCancelUser
	VerifyCancelUnsupported
	VerifyCancelKeyTransfer
	// VerifyCancelNoIdentity: the other side proved its device but not its user.
	VerifyCancelNoIdentity
	VerifyCancelOther
)

// Equal reports whether v and o render the same.
func (v Verification) Equal(o Verification) bool {
	return v.TxnID == o.TxnID && v.Phase == o.Phase && v.Incoming == o.Incoming &&
		v.UserID == o.UserID && v.RoomID == o.RoomID && v.DeviceID == o.DeviceID &&
		v.DeviceName == o.DeviceName && v.CancelKind == o.CancelKind &&
		bytes.Equal(v.QRCode, o.QRCode) && v.ScanAvailable == o.ScanAvailable && v.EmojiAvailable == o.EmojiAvailable &&
		slices.Equal(v.Emojis, o.Emojis) && slices.Equal(v.Decimals, o.Decimals)
}

// OffersQRCode reports whether the users may verify by a QR code in phase p:
// one shows a code and the other scans it.
func (p VerificationPhase) OffersQRCode() bool {
	return p == VerificationShowQR || p == VerificationScanQR
}

// Active reports whether a verification is in progress and needs the user's attention.
func (v Verification) Active() bool {
	return v.Phase != VerificationIdle && v.Phase != VerificationCancelled && v.Phase != VerificationVerified
}

// SearchHit represents a local FTS or room message search result.
type SearchHit struct {
	RoomID          id.RoomID
	RoomName        string
	EventID         id.EventID
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	SenderColorIdx  int
	Body            string
	// Snippet is the stretch of Body around the words searched for, with
	// those words marked. It is nil for a hit found without a query.
	Snippet   []search.Part
	Timestamp time.Time
}
