// balance-skill-query runs a single candidate query. Operator-only: do not
// expose this binary or its credentials to a model/tool shell.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/datasource"
)

func run(in io.Reader, out io.Writer, token string) error {
	// Bound input and reject unknown fields; token is not part of config.
	const maxConfig = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(in, maxConfig+1))
	if err != nil || len(raw) > maxConfig {
		return fmt.Errorf("invalid trusted configuration")
	}
	var c datasource.SkillQueryConfig
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return fmt.Errorf("invalid trusted configuration")
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return fmt.Errorf("invalid trusted configuration")
	}
	r, err := datasource.SkillQueryCandidate(context.Background(), c, token)
	if err != nil {
		return fmt.Errorf("invalid trusted configuration")
	}
	return json.NewEncoder(out).Encode(r)
}

func main() {
	if err := run(os.Stdin, os.Stdout, os.Getenv("BALANCE_SKILL_TOKEN")); err != nil {
		// Never print the upstream body, URL, token or decoder error.
		fmt.Fprintln(os.Stderr, "balance-skill-query: execution/configuration error")
		os.Exit(1)
	}
}
