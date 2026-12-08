//go:build !windows && !linux

package engine

import (
	"context"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

func StartPlatformWatchers(ctx context.Context, m *Monitor, cfg *config.Config) {}

func PlatformAdapters() []AdapterInfo { return listAdapters() }
