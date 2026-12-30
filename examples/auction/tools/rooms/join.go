package rooms

import (
	"context"
	"strconv"

	"auction/internal/lobby"
	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// JoinInput names the room to join.
type JoinInput struct {
	// The room's id, as rooms.list reports it.
	RoomID int `input:"room_id" check:"required,min=1"`
}

// JoinOptions: joining again changes nothing, and joining loses nothing.
var JoinOptions = pw.ToolOptions{Title: "Join an auction room", Scope: "rooms:bid", Effect: pw.EffectAdditive, Idempotent: true, ClosedWorld: true, Authorize: viewer.SignedIn, Page: "/rooms/{roomId}"}

// Join adds the caller to an open room's bidders, which rooms.bid requires.
// The host of a room cannot join it.
func Join(ctx context.Context, in JoinInput) (pw.ToolResult[Changed], error) {
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if room.ViewerIsCreator {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("you host auction room " + strconv.Itoa(in.RoomID) + ", so you cannot bid in it")
	}
	if _, err := queries.JoinRoom(ctx, in.RoomID, user.AccountID); err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	lobby.NotifyRoomsChanged()
	lobby.NotifyRoomChanged(in.RoomID)
	return pw.ToolResult[Changed]{
		Structured: Changed{RoomID: in.RoomID},
		Text:       "Joined auction room " + strconv.Itoa(in.RoomID) + ".",
		// Joining is what makes the room's bid form appear, so a person goes
		// on to the room they joined.
		Next: "/rooms/" + strconv.Itoa(in.RoomID),
	}, nil
}
