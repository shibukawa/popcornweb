// Package id_ is one auction room at /rooms/{id}. The page reads the
// Resources me.get and rooms.get, and posts its forms to the rooms tools. It
// holds no data and no handler of its own.
package id_

import (
	"context"
	"iter"
	"strconv"
	"time"

	"auction/internal/lobby"
	"auction/resources/rooms"

	"github.com/shibukawa/popcornweb/pw"
)

// WatchAuction is the room's live feed. It reads the Resource rooms.get, the
// same function the page loads and an MCP client reads, once now and again
// each time a tool reports a change to this room, so a bid or a comment
// appears on every open screen without a reload.
//
// It takes the request's context because it is a live external, the one kind
// of external a page may give one: a feed is what load cannot express.
func WatchAuction(ctx context.Context, roomID int) iter.Seq2[AuctionSnapshot, error] {
	return func(yield func(AuctionSnapshot, error) bool) {
		changed, unsubscribe := lobby.SubscribeRoom(roomID)
		defer unsubscribe()

		for {
			room, err := rooms.Get(ctx, rooms.GetInput{ID: roomID})
			if err != nil {
				yield(AuctionSnapshot{}, err)
				return
			}
			if !yield(snapshotOf(room), nil) {
				return
			}
			if room.Status == "closed" {
				// The delivery above paints the final activity first. The signal then
				// asks screens that originally rendered the open controls to reload,
				// so those forms are replaced by the server-rendered auction result.
				yield(AuctionSnapshot{}, pw.NamedSignal("auction.closed"))
				return
			}

			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
		}
	}
}

// snapshotOf copies the Resource into the type the template declares.
func snapshotOf(room rooms.Room) AuctionSnapshot {
	out := AuctionSnapshot{
		Room: AuctionRoom{
			Status:           room.Status,
			StartingAmount:   room.StartingAmount,
			CurrentAmount:    room.CurrentAmount,
			CreatedAt:        room.CreatedAt,
			ParticipantCount: room.ParticipantCount,
		},
		Events:     make([]AuctionEvent, 0, len(room.Events)),
		EventCount: room.EventCount,
	}
	for _, event := range room.Events {
		out.Events = append(out.Events, AuctionEvent{
			Id:         event.ID,
			EventType:  event.EventType,
			Amount:     event.Amount,
			AuthorName: event.AuthorName,
			Message:    event.Message,
			CreatedAt:  event.CreatedAt,
		})
	}
	return out
}

// FormatDollars renders the whole dollars of an amount in cents, grouped by
// thousands.
func FormatDollars(cents int) string {
	digits := strconv.Itoa(cents / 100)
	for index := len(digits) - 3; index > 0; index -= 3 {
		digits = digits[:index] + "," + digits[index:]
	}
	return digits
}

// FormatCents renders the two cent digits of an amount in cents.
func FormatCents(cents int) string {
	remainder := cents % 100
	if remainder < 10 {
		return "0" + strconv.Itoa(remainder)
	}
	return strconv.Itoa(remainder)
}

// AmountValue renders cents for a number input's value/min attribute: no
// grouping and no currency sign, so the browser reads it back as a number.
func AmountValue(cents int) string {
	return strconv.Itoa(cents/100) + "." + FormatCents(cents)
}

// FormatCreatedAt renders when something happened.
func FormatCreatedAt(createdAt time.Time) string {
	return createdAt.Local().Format("Jan 2, 15:04")
}
