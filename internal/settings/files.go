package settings

import (
	"github.com/aurimasniekis/go-x/apperr"
)

// MaxFileMB is the most that can be set for one file. A file is in memory as a
// whole while it is checked, stored and sent, several times over, and storing
// it holds up every other change. docs/configuration.md has the numbers.
const MaxFileMB = 100

// FilesValues limit the files of conversations and tasks. Lowering a limit is
// about new files only.
type FilesValues struct {
	FileMB        int `json:"file_mb" minimum:"1" maximum:"100" doc:"Size of one file, in MB of 1024 × 1024 bytes. Telegram's bots download at most 20 MB, and SpaceMan takes 25 MB unless it is set otherwise."`
	TotalMB       int `json:"total_mb" minimum:"1" maximum:"1048576" doc:"All files together. The database and each of its backups grow by as much."`
	MessageFiles  int `json:"message_files" minimum:"1" maximum:"100" doc:"Files of one message"`
	TaskFiles     int `json:"task_files" minimum:"1" maximum:"100" doc:"Files of one task. SpaceMan takes 20."`
	PersonDailyMB int `json:"person_daily_mb" minimum:"0" maximum:"1048576" doc:"What one person may add in 24 hours; 0: no limit"`
}

// Files is the section of FilesValues.
//
//nolint:gochecknoglobals // read-only definition
var Files = Define("files", "Files", func() FilesValues {
	return FilesValues{FileMB: 20, TotalMB: 1024, MessageFiles: 10, TaskFiles: 20, PersonDailyMB: 200}
}, func(s *FilesValues, v *apperr.Validation) {
	between := func(n, low, high int, field string) {
		v.Check(n >= low && n <= high, field, "must be %d to %d", low, high)
	}
	between(s.FileMB, 1, MaxFileMB, "file_mb")
	between(s.TotalMB, 1, 1<<20, "total_mb")
	between(s.MessageFiles, 1, 100, "message_files")
	between(s.TaskFiles, 1, 100, "task_files")
	between(s.PersonDailyMB, 0, 1<<20, "person_daily_mb")
}, nil)
