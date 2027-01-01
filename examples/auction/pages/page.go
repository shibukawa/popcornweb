// Package pages is the lobby at /. The page reads the Resources me.get and,
// through its live feed, rooms.list, and posts its forms to the tools
// rooms.create and rooms.join. It holds no data and no handler of its own.
// Anyone may see it; the forms are for a signed-in person.
package pages

import (
	"context"
	"iter"
	"net/url"
	"strconv"
	"time"

	"auction/internal/lobby"
	"auction/resources/rooms"

	"github.com/shibukawa/popcornweb/pw"
)

// Access: the lobby is the top page, so it answers everyone. A signed-out
// visitor sees the open rooms and a way to sign in where the forms would be.
var Access = pw.PageAccess{SignIn: pw.SignInOptional}

// WatchRooms is the lobby's live feed. It reads the Resource rooms.list, the
// same function an MCP client reads, once now and again each time a tool
// reports a change to the lobby, so a room another person opens appears
// without a reload.
//
// It takes the request's context because it is a live external: a page reads
// a one-shot value through load, and a feed is the one thing load cannot
// express. The context carries the signed-in viewer rooms.List marks rooms for.
func WatchRooms(ctx context.Context) iter.Seq2[RoomList, error] {
	return func(yield func(RoomList, error) bool) {
		changed, unsubscribe := lobby.Subscribe()
		defer unsubscribe()

		for {
			list, err := rooms.List(ctx, rooms.ListInput{})
			if err != nil {
				yield(RoomList{}, err)
				return
			}
			if !yield(fromList(list), nil) {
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

// fromList copies the Resource into the type the template declares.
func fromList(list rooms.RoomList) RoomList {
	out := RoomList{Rooms: make([]Room, 0, len(list.Rooms)), Count: list.Count}
	for _, room := range list.Rooms {
		out.Rooms = append(out.Rooms, Room{
			Id:                  room.ID,
			Path:                url.URL{Path: "/rooms/" + strconv.Itoa(room.ID)},
			Title:               room.Title,
			Subject:             room.Subject,
			SubjectDescription:  room.SubjectDescription,
			CreatorName:         room.CreatorName,
			StartingAmount:      room.StartingAmount,
			CreatedAt:           room.CreatedAt,
			ParticipantCount:    room.ParticipantCount,
			ViewerIsCreator:     room.ViewerIsCreator,
			ViewerIsParticipant: room.ViewerIsParticipant,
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

// FormatCreatedAt renders when a room opened.
func FormatCreatedAt(createdAt time.Time) string {
	return createdAt.Local().Format("Jan 2, 15:04")
}
