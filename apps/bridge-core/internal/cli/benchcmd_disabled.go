// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

//go:build !bench

package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

// The bench harness is a development/evaluation tool, not part of the shipped
// control plane: a plain build leaves internal/memory/bench out of the binary
// entirely. Build with `-tags bench` to include the real command.
func newMemoryBenchCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "bench",
		Short: "Measure whether learned site cards change what an agent does (not built in this binary)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return errors.New("this bridge build does not include the bench harness; rebuild with `-tags bench`")
		},
	}
}
