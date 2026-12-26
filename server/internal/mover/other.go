//go:build !linux

package mover

import (
	"context"
	"errors"
	"io"
	"log/slog"
)

// The renames that never replace anything, and the paths that cannot leave the
// library, are Linux only. There is no weaker form for other systems.
var errLinuxOnly = errors.New("移動係は Linux だけで動きます")

func Run(context.Context, Config, *slog.Logger) error { return errLinuxOnly }
func Init(Config, string, io.Writer) error            { return errLinuxOnly }
func ReturnAll(Config, *slog.Logger, io.Writer) error { return errLinuxOnly }
func Healthy(string) error                            { return errLinuxOnly }
