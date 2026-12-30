package inbox

import (
	"errors"
	"testing"

	"github.com/keshon/gektor/internal/llm"
)

func TestRecallRacesConsumptionWithoutDuplicateDelivery(t *testing.T) {
	for range 100 {
		var box Inbox
		if err := box.Send("message", "shot.png"); err != nil {
			t.Fatal(err)
		}
		preview, count, _ := box.Preview()
		preview.Images[0] = "mutated"
		if count != 1 {
			t.Fatal(count)
		}
		taken := make(chan []llm.Message, 1)
		go func() { taken <- box.Take(false) }()
		recalled, ok := box.RecallLatest()
		delivered := <-taken
		if (ok && len(delivered) != 0) || (!ok && len(delivered) != 1) {
			t.Fatal("input lost or delivered twice")
		}
		if ok {
			if recalled.Images[0] != "shot.png" {
				t.Fatal("snapshot changed pending input")
			}
		} else if delivered[0].Images[0] != "shot.png" {
			t.Fatal("snapshot changed delivered input")
		}
		if box.Len() != 0 {
			t.Fatal("recall left pending input")
		}
	}
}

func TestFinishAndConcurrentSendCannotLoseMessage(t *testing.T) {
	for range 500 {
		box := &Inbox{}
		done := make(chan error, 1)
		go func() { done <- box.Send("message") }()
		inputs := box.Take(true)
		err := <-done
		inputs = append(inputs, box.Stop()...)
		if (err == nil && len(inputs) != 1) || (err != nil && (!errors.Is(err, ErrInputClosed) || len(inputs) != 0)) {
			t.Fatalf("send=%v messages=%v", err, inputs)
		}
	}
}

func TestAcceptsImagesWithoutText(t *testing.T) {
	var box Inbox
	if err := box.Send("", "shot.png"); err != nil {
		t.Fatal(err)
	}
	if box.Len() != 1 {
		t.Fatal("image-only input missing")
	}
	if err := box.Send(""); err == nil {
		t.Fatal("accepted empty input")
	}
}

func TestEditsByIdentityAndKeepsOrder(t *testing.T) {
	var box Inbox
	for _, text := range []string{"first", "second", "third"} {
		if err := box.Send(text, "shot.png"); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := box.Inputs()
	snapshot[1].Message.Images[0] = "changed.png"
	if err := box.EditInput(snapshot[1].ID, "edited"); err != nil {
		t.Fatal(err)
	}
	if err := box.RemoveInput(snapshot[0].ID); err != nil {
		t.Fatal(err)
	}
	after := box.Inputs()
	if len(after) != 2 || after[0].ID != snapshot[1].ID || after[0].Message.Content != "edited" || after[0].Message.Images[0] != "shot.png" || after[1].Message.Content != "third" {
		t.Fatalf("bad queue: %+v", after)
	}
	if err := box.RemoveInput(snapshot[0].ID); !errors.Is(err, ErrInputMissing) {
		t.Fatal(err)
	}
	box.Take(false)
	box.Send("new")
	if err := box.EditInput(snapshot[1].ID, "stale"); !errors.Is(err, ErrInputMissing) {
		t.Fatal(err)
	}
	if box.Inputs()[0].Message.Content != "new" {
		t.Fatal("stale edit changed another message")
	}
}

func TestEditAndRemoveRaceReceipt(t *testing.T) {
	for _, remove := range []bool{false, true} {
		for range 100 {
			var box Inbox
			box.SetSteering(true)
			box.Send("original", "image.png")
			id := box.Inputs()[0].ID
			done := make(chan struct{})
			go func() { yielded := false; box.Admit(&yielded); close(done) }()
			var err error
			if remove {
				err = box.RemoveInput(id)
			} else {
				err = box.EditInput(id, "edited")
			}
			<-done
			inputs := box.Inputs()
			if err != nil && !errors.Is(err, ErrInputReceived) {
				t.Fatal(err)
			}
			if errors.Is(err, ErrInputReceived) {
				if len(inputs) != 1 || !inputs[0].Received || inputs[0].Message.Content != "original" {
					t.Fatalf("changed received input: %+v", inputs)
				}
			} else if remove {
				if len(inputs) != 0 {
					t.Fatal("remove was not atomic")
				}
			} else if inputs[0].Message.Content != "edited" || inputs[0].Message.Images[0] != "image.png" {
				t.Fatal("edit lost data")
			}
			if len(inputs) > 0 {
				if err := box.EditInput(id, "late"); !errors.Is(err, ErrInputReceived) {
					t.Fatal(err)
				}
				if err := box.RemoveInput(id); !errors.Is(err, ErrInputReceived) {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestNilReceiverIsSafe(t *testing.T) {
	var box *Inbox
	if err := box.Send("x"); err == nil {
		t.Fatal("nil inbox accepted input")
	}
	if box.Len() != 0 {
		t.Fatal(box.Len())
	}
	if box.Take(true) != nil {
		t.Fatal("nil inbox returned input")
	}
	if box.Stop() != nil {
		t.Fatal("nil inbox stopped with input")
	}
	if box.Inputs() != nil {
		t.Fatal("nil inbox returned input")
	}
	yielded := false
	if !box.Admit(&yielded) {
		t.Fatal("nil inbox withheld admission")
	}
}
