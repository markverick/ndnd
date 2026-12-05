package sync

import (
	"errors"
	"testing"
	"time"

	enc "github.com/named-data/ndnd/std/encoding"
	"github.com/named-data/ndnd/std/ndn"
	"github.com/named-data/ndnd/std/ndn/svs_ps"
)

type gapClient struct {
	MockClient
	pending []ndn.ConsumeExtArgs
}

func (c *gapClient) ConsumeExt(args ndn.ConsumeExtArgs) { c.pending = append(c.pending, args) }

type gapStatus struct {
	ndn.ConsumeState
	name    enc.Name
	err     error
	content enc.Wire
}

func (s gapStatus) Name() enc.Name { return s.name }
func (s gapStatus) Error() error   { return s.err }
func (s gapStatus) Content() enc.Wire {
	if s.content != nil {
		return s.content
	}
	return enc.Wire{[]byte("publication")}
}

func TestSvsALOResyncOnError(t *testing.T) {
	for _, failure := range []string{"publication", "history", "stale-history"} {
		t.Run(failure, func(t *testing.T) {
			node, _ := enc.NameFromStr("/publisher")
			receiver, _ := enc.NameFromStr("/receiver")
			group, _ := enc.NameFromStr("/group")
			client := &gapClient{}
			opts := SvsAloOpts{Name: receiver, ResyncOnError: true, MaxPipelineSize: 10, Svs: SvSyncOpts{Client: client, GroupPrefix: group}}
			if failure != "publication" {
				opts.Snapshot = &SnapshotNodeHistory{Client: client, Threshold: 100}
			}
			alo, err := NewSvsALO(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer alo.svs.ticker.Stop()
			if failure == "stale-history" {
				alo.state.Set(node.TlvStr(), 1, svsDataState{Known: 1, Pending: 1, Latest: 1})
			}
			if err = alo.SubscribePublisher(node, func(SvsPub) {}); err != nil {
				t.Fatal(err)
			}
			alo.onSvsUpdate(SvSyncUpdate{Name: node, Boot: 1, High: 10000})
			if len(client.pending) == 0 || len(client.pending) > 11 {
				t.Fatal("invalid receive window")
			}
			requests := client.pending
			client.pending = nil
			if failure == "stale-history" {
				requests[0].Callback(gapStatus{name: requests[0].Name, content: (&svs_ps.HistoryIndex{SeqNos: []uint64{1}}).Encode()})
			} else {
				requests[0].Callback(gapStatus{name: requests[0].Name, err: errors.New("permanently unavailable")})
			}
			var unavailable SvsPub
			select {
			case unavailable = <-alo.outpipe:
			case <-time.After(4 * time.Second):
				t.Fatal("unavailable history blocked delivery")
			}
			if !unavailable.IsUnavailable || unavailable.SeqNum != 10000 {
				t.Fatal("backlog was not abandoned")
			}
			for _, request := range requests[1:] {
				request.Callback(gapStatus{name: request.Name})
			}
			state := alo.state.Get(node.TlvStr(), 1)
			if state.Known != 10000 || len(state.PendingPubs) != 0 {
				t.Fatal("abandoned backlog retained")
			}
			alo.onSvsUpdate(SvSyncUpdate{Name: node, Boot: 1, High: 10001})
			if len(client.pending) != 1 {
				t.Fatal("future publication was not requested")
			}
			request := client.pending[0]
			request.Callback(gapStatus{name: request.Name})
			select {
			case pub := <-alo.outpipe:
				if pub.IsUnavailable || pub.SeqNum != 10001 {
					t.Fatal("future publication was not delivered")
				}
			case <-time.After(time.Second):
				t.Fatal("future publication remained blocked")
			}
			if alo.state.Get(node.TlvStr(), 1).Known != 10001 {
				t.Fatal("future progress not recorded")
			}
		})
	}
}

func TestSvsALOResyncPrioritizesCurrentBoot(t *testing.T) {
	node, _ := enc.NameFromStr("/publisher")
	receiver, _ := enc.NameFromStr("/receiver")
	group, _ := enc.NameFromStr("/group")
	client := &gapClient{}
	alo, err := NewSvsALO(SvsAloOpts{Name: receiver, ResyncOnError: true, MaxPipelineSize: 10, Svs: SvSyncOpts{Client: client, GroupPrefix: group}})
	if err != nil {
		t.Fatal(err)
	}
	defer alo.svs.ticker.Stop()
	if err = alo.SubscribePublisher(node, func(SvsPub) {}); err != nil {
		t.Fatal(err)
	}
	alo.onSvsUpdate(SvSyncUpdate{Name: node, Boot: 1, High: 10000})
	first := client.pending[0]
	client.pending = client.pending[1:]
	alo.onSvsUpdate(SvSyncUpdate{Name: node, Boot: 2, High: 1})
	first.Callback(gapStatus{name: first.Name})
	next := client.pending[len(client.pending)-1]
	if next.Name.At(-3).NumberVal() != 2 || next.Name.At(-2).NumberVal() != 1 {
		t.Fatal("old backlog starved the current boot")
	}
	if len(client.pending) > 11 {
		t.Fatal("prioritization exceeded pipeline bound")
	}
}
