package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/importer"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
)

// libraryService serves the demo folders and the library's status. Matches, files and
// reparsing come with grouping.
type libraryService struct {
	tfparserv1connect.UnimplementedLibraryServiceHandler

	ctx      context.Context // the server's: background scans outlive the request
	store    *store.Store
	importer *importer.Importer // nil when parsing is off (tests)
	settings func() *tfparserv1.Settings
}

func (s *libraryService) ListDemoFolders(ctx context.Context, _ *connect.Request[tfparserv1.ListDemoFoldersRequest]) (*connect.Response[tfparserv1.ListDemoFoldersResponse], error) {
	folders, err := s.store.Folders(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.ListDemoFoldersResponse{}
	for _, f := range folders {
		res.Folders = append(res.Folders, demoFolder(f))
	}
	return connect.NewResponse(res), nil
}

func demoFolder(f store.FolderStats) *tfparserv1.DemoFolder {
	// live_watching stays false until file events exist: periodic rescans only.
	return &tfparserv1.DemoFolder{Path: f.Path, DemoCount: int32(f.Demos), TotalBytes: f.TotalBytes}
}

// AddDemoFolder starts watching a folder; its demos are imported in the background.
func (s *libraryService) AddDemoFolder(ctx context.Context, req *connect.Request[tfparserv1.AddDemoFolderRequest]) (*connect.Response[tfparserv1.AddDemoFolderResponse], error) {
	path := filepath.Clean(req.Msg.GetPath())
	if !filepath.IsAbs(path) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the folder must be an absolute path"))
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("folder not found"))
	}
	// The same folder spelled differently (Windows ignores case) is already watched.
	existing, err := s.store.Folders(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for _, f := range existing {
		if game.SamePath(f.Path, path) {
			return connect.NewResponse(&tfparserv1.AddDemoFolderResponse{Folder: demoFolder(f)}), nil
		}
	}
	if err := s.store.AddFolder(ctx, path); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if s.importer != nil {
		go s.importer.ScanFolder(s.ctx, path)
	}
	return connect.NewResponse(&tfparserv1.AddDemoFolderResponse{Folder: &tfparserv1.DemoFolder{Path: path}}), nil
}

// RemoveDemoFolder stops watching a folder. Files and stats are kept.
func (s *libraryService) RemoveDemoFolder(ctx context.Context, req *connect.Request[tfparserv1.RemoveDemoFolderRequest]) (*connect.Response[tfparserv1.RemoveDemoFolderResponse], error) {
	if err := s.store.RemoveFolder(ctx, filepath.Clean(req.Msg.GetPath())); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.RemoveDemoFolderResponse{}), nil
}

func (s *libraryService) GetLibraryStatus(ctx context.Context, req *connect.Request[tfparserv1.GetLibraryStatusRequest]) (*connect.Response[tfparserv1.GetLibraryStatusResponse], error) {
	c, err := s.store.LibraryCounts(ctx, version.Parser)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetLibraryStatusResponse{
		Matches: int32(c.Matches), DemoFiles: int32(c.Files), Outdated: int32(c.Outdated), Failed: int32(c.Failed),
		SourceMissing: int32(c.SourceMissing), TotalBytes: c.Bytes,
	}
	if s.importer != nil {
		st := s.importer.Status()
		res.Queued = int32(st.Queued)
		if st.Queued > 0 {
			res.ParseDone, res.ParseTotal = int32(st.Done), int32(st.Done+st.Queued)
		}
	}
	latest, err := s.store.LatestDownloads(ctx, int64(req.Msg.GetPerspectiveSteamId()), 3)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for _, m := range latest {
		res.Latest = append(res.Latest, &tfparserv1.LatestMatch{MatchId: strconv.FormatInt(m.MatchID, 10), Map: m.Map,
			OwnScore: m.OwnScore, EnemyScore: m.EnemyScore, DownloadedAt: timestamppb.New(time.UnixMilli(m.AtMs))})
	}
	return connect.NewResponse(res), nil
}

// SuggestDemoFolders lists the games' demo folders found on this PC, with what's in them, for the
// setup wizard. Folders already watched are included; the UI shows them as added.
func (s *libraryService) SuggestDemoFolders(ctx context.Context, _ *connect.Request[tfparserv1.SuggestDemoFoldersRequest]) (*connect.Response[tfparserv1.SuggestDemoFoldersResponse], error) {
	picked := ""
	if s.settings != nil {
		picked = s.settings().GetCs2Folder()
	}
	res := &tfparserv1.SuggestDemoFoldersResponse{}
	for _, f := range game.DemoFolders(picked) {
		n, size := importer.CountDemos(ctx, f.Path)
		res.Folders = append(res.Folders, &tfparserv1.SuggestedFolder{Path: f.Path, Label: f.Label, DemoCount: int32(n), TotalBytes: size})
	}
	return connect.NewResponse(res), nil
}

// ListMatchFiles lists a match's demo files, the primary demo's first: the UI's "Show file".
func (s *libraryService) ListMatchFiles(ctx context.Context, req *connect.Request[tfparserv1.ListMatchFilesRequest]) (*connect.Response[tfparserv1.ListMatchFilesResponse], error) {
	id, err := strconv.ParseInt(req.Msg.GetMatchId(), 10, 64)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("match not found"))
	}
	files, err := s.store.MatchFiles(ctx, id)
	if errors.Is(err, store.ErrNoMatch) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("match not found"))
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.ListMatchFilesResponse{}
	for _, f := range files {
		kind := tfparserv1.DemoFile_KIND_UNSPECIFIED
		switch f.Source {
		case 1:
			kind = tfparserv1.DemoFile_KIND_SERVER
		case 2:
			kind = tfparserv1.DemoFile_KIND_POV
		}
		res.Files = append(res.Files, &tfparserv1.DemoFile{
			Id: strconv.FormatInt(f.ID, 10), Path: f.Path, Present: f.Present, SizeBytes: f.Size, Blake3: f.Hash,
			Kind: kind, Primary: f.Primary, Partial: f.Partial, FoundAt: timestamppb.New(f.FoundAt),
		})
	}
	return connect.NewResponse(res), nil
}

// ReparseMatches parses matches' demos again. Only a list of matches is supported so far.
func (s *libraryService) ReparseMatches(ctx context.Context, req *connect.Request[tfparserv1.ReparseMatchesRequest]) (*connect.Response[tfparserv1.ReparseMatchesResponse], error) {
	ids := req.Msg.GetMatchIds().GetIds()
	if len(ids) == 0 {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("only reparsing a list of matches is available yet"))
	}
	matchIDs := make([]int64, 0, len(ids))
	for _, s := range ids {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid match ID %q", s))
		}
		matchIDs = append(matchIDs, id)
	}
	n, err := s.store.Reparse(ctx, matchIDs)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if s.importer != nil && n > 0 {
		if err := s.importer.Requeue(s.ctx); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	// Progress arrives as the import job's events.
	return connect.NewResponse(&tfparserv1.ReparseMatchesResponse{JobId: "import", Queued: int32(n)}), nil
}
