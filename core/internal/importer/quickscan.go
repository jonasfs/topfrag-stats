package importer

import (
	"context"
	"log"

	"google.golang.org/protobuf/types/known/timestamppb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/store"
)

const quickScanJobID = "quick-scan"

// startQuickScan reads the players of every demo full parsing hasn't reached, unless a quick
// scan is already running: it then picks the new demos up when it checks the queue again.
func (im *Importer) startQuickScan(ctx context.Context) {
	im.mu.Lock()
	if im.scanning {
		im.rescan = true
		im.mu.Unlock()
		return
	}
	im.scanning = true
	im.mu.Unlock()
	go func() {
		for {
			im.quickScan(ctx)
			im.mu.Lock()
			again := im.rescan && ctx.Err() == nil
			im.rescan = false
			if !again {
				im.scanning = false
			}
			im.mu.Unlock()
			if !again {
				return
			}
		}
	}()
}

// quickScan runs the worker in roster mode over the unread demos, newest first. A demo the worker
// crashes or hangs on is marked read with no players, so it can't stop the scan; full parsing
// deals with it later.
func (im *Importer) quickScan(ctx context.Context) {
	items, err := im.st.RosterQueue(ctx)
	if err != nil || len(items) == 0 {
		if err != nil && ctx.Err() == nil {
			log.Printf("quick scan: %v", err)
		}
		return
	}
	total, done := len(items), 0
	im.publishQuickScan(done, total, false)
	for len(items) > 0 && ctx.Err() == nil {
		paths := make([]string, len(items))
		for i, it := range items {
			paths[i] = it.Path
		}
		next := 0
		answered, err := im.sup.Rosters(ctx, paths, func(r *parsev1.Roster) {
			it := items[next] // answers come in the order of the paths
			next++
			players := make([]store.RosterPlayer, 0, len(r.GetPlayers()))
			for _, p := range r.GetPlayers() {
				players = append(players, store.RosterPlayer{SteamID: int64(p.GetSteamId()), Name: p.GetName()})
			}
			if err := im.st.SaveRoster(ctx, it.DemoID, players); err != nil && ctx.Err() == nil {
				log.Printf("quick scan: saving demo %d: %v", it.DemoID, err)
			}
			done++
			im.publishQuickScan(done, total, false)
		})
		if err != nil {
			log.Printf("quick scan: %v", err) // the worker couldn't start: full parsing reports it
			break
		}
		if answered == 0 && ctx.Err() == nil && im.sup.Status().Paused {
			break // paused: the next folder scan starts it again
		}
		items = items[answered:]
		if len(items) > 0 && ctx.Err() == nil {
			log.Printf("quick scan: no answer for %s; skipping it", items[0].Path)
			if err := im.st.SaveRoster(ctx, items[0].DemoID, nil); err != nil {
				log.Printf("quick scan: saving demo %d: %v", items[0].DemoID, err)
			}
			items = items[1:]
			done++
		}
	}
	im.publishQuickScan(done, total, true)
}

func (im *Importer) publishQuickScan(done, total int, finished bool) {
	if im.publish == nil {
		return
	}
	im.publish(&tfparserv1.WatchEventsResponse{
		Time: timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_JobProgress{JobProgress: &tfparserv1.JobProgress{
			JobId: quickScanJobID, Kind: tfparserv1.JobProgress_KIND_QUICK_SCAN,
			Done: int32(done), Total: int32(total), Finished: finished,
		}},
	})
}
