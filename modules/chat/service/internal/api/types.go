package api

type HealthInput struct{}

type HealthOutput struct {
	Body struct {
		OK bool `json:"ok"`
	}
}

type MessageOut struct {
	ID                int64          `json:"id"`
	SenderUsername    string         `json:"sender_username"`
	GroupName         string         `json:"group_name,omitempty"`
	RecipientUsername string         `json:"recipient_username,omitempty"`
	CustomGroupID     int64          `json:"custom_group_id,omitempty"`
	Content           string         `json:"content"`
	CreatedAt         string         `json:"created_at"`
	EditedAt          string         `json:"edited_at,omitempty"`
	DeletedAt         string         `json:"deleted_at,omitempty"`
	Attachment        *AttachmentOut `json:"attachment,omitempty"`
	ReplyTo           *ReplyOut      `json:"reply_to,omitempty"`
	Reactions         []ReactionOut  `json:"reactions,omitempty"`
}

// ReactionOut is one emoji on a message and who put it there, in the order
// the first person to use it did.
type ReactionOut struct {
	Emoji string   `json:"emoji"`
	Users []string `json:"users"`
}

// ReplyOut is the quote shown above a reply: who said it and the start of
// what they said (empty with Deleted set if the original was deleted).
type ReplyOut struct {
	ID      int64  `json:"id"`
	Sender  string `json:"sender_username"`
	Content string `json:"content"`
	Deleted bool   `json:"deleted,omitempty"`
}

type AttachmentOut struct {
	ID       int    `json:"id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size_bytes"`
}

type UserOut struct {
	Username string `json:"username"`
	Online   bool   `json:"online"`
}

type ActionOutput struct {
	Body struct {
		Success bool `json:"success"`
	}
}
