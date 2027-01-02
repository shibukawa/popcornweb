package rooms

import (
	"context"
	"strconv"
	"strings"

	"auction/internal/lobby"
	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// MessageInput is the comment to post.
type MessageInput struct {
	// The room's id, as rooms.list reports it.
	RoomID int `input:"room_id" check:"required,min=1"`
	// The comment, shown to everyone in the room.
	Message string `input:"message" check:"required,maxlen=500"`
}

// MessageOptions: a comment adds to the room's history and loses nothing. It
// is the host's, so it needs rooms:host as opening and closing a room do.
var MessageOptions = pw.ToolOptions{Title: "Comment as the host of an auction room", Scope: "rooms:host", Effect: pw.EffectAdditive, ClosedWorld: true, Authorize: viewer.SignedIn, Page: "/rooms/{roomId}"}

// Message posts the host's comment to everyone in an open room. Only the
// room's host may comment.
func Message(ctx context.Context, in MessageInput) (pw.ToolResult[Changed], error) {
	if strings.TrimSpace(in.Message) == "" {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("a comment must not be blank")
	}
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if !room.ViewerIsCreator {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("only the host of auction room " + strconv.Itoa(in.RoomID) + " can comment")
	}
	if _, err := queries.PostHostMessage(ctx, in.RoomID, user.AccountID, in.Message); err != nil {
		if isAuctionConflict(err) {
			return pw.ToolResult[Changed]{}, pw.ToolFailure("auction room " + strconv.Itoa(in.RoomID) + " is closed")
		}
		return pw.ToolResult[Changed]{}, err
	}
	lobby.NotifyRoomChanged(in.RoomID)
	return pw.ToolResult[Changed]{
		Structured: Changed{RoomID: in.RoomID},
		Text:       "Posted a comment to auction room " + strconv.Itoa(in.RoomID) + ".",
	}, nil
}
