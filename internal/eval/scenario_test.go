package eval

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInvalidScenarios(t *testing.T) {
	for _, tc := range []struct{ name, scenario, detail string }{
		{"unknown expectation", "expect: {equal: hi}", "equal"},
		{"no checks", "name: hi", "no checks"},
		{"bad regex", "expect: {regex: ['[']}", "regexp"},
		{"no judge", "expect: {criteria: [polite]}", "judge"},
		{"empty command", "expect: {checks: {lint: []}}", "non-empty command"},
		{"empty name", "expect: {checks: {' ': [echo]}}", "empty check name"},
		{"run override", "run: {command: [echo]}", "run"},
		{"setup override", "setup: [[echo]]", "setup"},
		{"teardown override", "teardown: [[echo]]", "teardown"},
		{"sandbox override", "sandbox: {exec: [env]}", "sandbox"},
		{"judge override", "judge: {command: [true]}", "judge"},
		{"unused arguments", "expect: {equals: hi}\nargs: [one]", "{args}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadInvalid(t, tc.scenario)

			assert.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestScenarioArgs(t *testing.T) {
	r := run(t, `run:
  command: [printf, '%s|%s|%s', '{args}', '{input}']`, `input: question
args: ['two words', '{input}']
expect:
  equals: 'two words|{input}|question'`)

	assert.Equal(t, StatusPass, r.Status)
	assert.Equal(t, []string{"two words", "{input}"}, r.Args)
}
