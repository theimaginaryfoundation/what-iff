package datastore

import (
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
)

// transcriptOrder is the order an export writes a chat's messages in. Older imports can hold a
// question and its answer with the same sent_at, so the user's message goes first (Desc: "User" sorts
// after "Assistant"). The id, which is random, only keeps the order stable.
func transcriptOrder() []chatmessage.OrderOption {
	return []chatmessage.OrderOption{
		ent.Asc(chatmessage.FieldSentAt), ent.Desc(chatmessage.FieldOrigin), ent.Asc(chatmessage.FieldID),
	}
}

// afterInTranscript matches the messages that follow last in transcriptOrder.
func afterInTranscript(last *ent.ChatMessage) predicate.ChatMessage {
	sameTime := chatmessage.And(chatmessage.OriginEQ(last.Origin), chatmessage.IDGT(last.ID))
	if last.Origin == chatmessage.OriginUser {
		sameTime = chatmessage.Or(sameTime, chatmessage.OriginEQ(chatmessage.OriginAssistant))
	}
	return chatmessage.Or(
		chatmessage.SentAtGT(last.SentAt),
		chatmessage.And(chatmessage.SentAtEQ(last.SentAt), sameTime),
	)
}
