package rooms

import (
	"context"
	"strconv"

	"auction/internal/lobby"
	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// CreateInput is the room to open.
type CreateInput struct {
	// The room's name.
	Title string `input:"title" check:"required,maxlen=80"`
	// The item for sale.
	Subject string `input:"subject" check:"required,maxlen=120"`
	// What a bidder should know about the item.
	SubjectDescription string `input:"subject_description" check:"maxlen=1000"`
	// The opening price in dollars, such as "10" or "10.50".
	StartingAmount string `input:"starting_amount" check:"required,pattern=^[0-9]+([.][0-9][0-9]?)?$"`
}

// CreateOptions: opening a room loses nothing and touches nothing outside
// the application.
var CreateOptions = pw.ToolOptions{Title: "Open an auction room", Scope: "rooms:host", Effect: pw.EffectAdditive, ClosedWorld: true, Authorize: viewer.SignedIn, Page: "/rooms/{roomId}"}

// Create opens a new auction room hosted by the caller, and returns its id.
// Bidding opens at once: others join with rooms.join and bid with rooms.bid.
func Create(ctx context.Context, in CreateInput) (pw.ToolResult[Changed], error) {
	user, err := viewer.Account(ctx)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	startingAmount, err := parseAmountCents(in.StartingAmount)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	// The account row was written when the caller signed in (see
	// handlers/accounts.go), so the room can reference it.
	room, err := queries.CreateRoom(ctx, user.AccountID, in.Title, in.Subject, in.SubjectDescription, startingAmount)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	lobby.NotifyRoomsChanged()
	return pw.ToolResult[Changed]{
		Structured: Changed{RoomID: room.Id},
		Text:       "Opened auction room " + strconv.Itoa(room.Id) + " at " + formatCents(startingAmount) + ".",
		// A person who opened a room from the lobby goes on to it.
		Next: "/rooms/" + strconv.Itoa(room.Id),
	}, nil
}
