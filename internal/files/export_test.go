package files

import "time"

// References are the tables the sweep looks at.
var References = references

// DownloadTime returns how long a download may take, and lets a test change it.
func (s *Service) DownloadTime() func(int64) time.Duration { return s.downloadTime }

// SetDownloadTime changes how long a download may take.
func (s *Service) SetDownloadTime(f func(int64) time.Duration) { s.downloadTime = f }
