package server

import (
	"fmt"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/config"
)

// defaultSettings are used until the user changes something.
func defaultSettings(dataDir string) *tfparserv1.Settings {
	return &tfparserv1.Settings{
		Notifications: &tfparserv1.NotificationSettings{
			NewBans:         true,
			StatsReady:      true,
			UpdateAvailable: true,
		},
		// Off until the user turns it on in the wizard or Settings: installing never
		// adds a startup entry.
		StartAtLogin: false,
		Port:         config.DefaultPort,
		Backup: &tfparserv1.BackupSettings{
			Folder:       filepath.Join(dataDir, "backups"),
			IntervalDays: 7, // weekly
			KeepCount:    4,
		},
	}
}

// applyMask copies the fields named in paths (e.g. "port", "notifications.new_bans") from src to dst.
// A named field that is unset in src is cleared in dst.
func applyMask(dst, src proto.Message, paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("update_mask must name at least one field")
	}
	for _, path := range paths {
		if err := copyPath(dst.ProtoReflect(), src.ProtoReflect(), strings.Split(path, ".")); err != nil {
			return fmt.Errorf("update_mask %q: %w", path, err)
		}
	}
	return nil
}

func copyPath(dst, src protoreflect.Message, parts []string) error {
	fd := dst.Descriptor().Fields().ByName(protoreflect.Name(parts[0]))
	if fd == nil {
		return fmt.Errorf("unknown field %q", parts[0])
	}
	if len(parts) == 1 {
		if src.Has(fd) {
			dst.Set(fd, src.Get(fd))
		} else {
			dst.Clear(fd)
		}
		return nil
	}
	if fd.Message() == nil || fd.IsList() || fd.IsMap() {
		return fmt.Errorf("%q has no subfields", parts[0])
	}
	child := dst.Mutable(fd).Message()
	if !src.Has(fd) {
		// Every subfield of an unset message is unset: copy from an empty one.
		return copyPath(child, child.New(), parts[1:])
	}
	return copyPath(child, src.Get(fd).Message(), parts[1:])
}

func validateSettings(s *tfparserv1.Settings) error {
	if s.GetPort() < 1024 || s.GetPort() > 65535 {
		return fmt.Errorf("port must be between 1024 and 65535")
	}
	if s.GetParseWorkers() < 0 || s.GetParseWorkers() > 4 {
		return fmt.Errorf("parse workers must be 0 (Auto) to 4")
	}
	if b := s.GetBackup(); b != nil && (b.GetIntervalDays() < 1 || b.GetKeepCount() < 1) {
		return fmt.Errorf("backup interval and keep count must be at least 1")
	}
	return nil
}
