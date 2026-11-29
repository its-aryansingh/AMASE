package waste

import (
	"encoding/json"
	"testing"
)

func TestShellRecognition(t *testing.T) {
	for _, tc := range []struct {
		source         string
		test, mutation bool
	}{
		{"go test ./...", true, false},
		{"go test -c ./...", false, false},
		{"go test -c=false ./...", true, false},
		{"go test -c -c=false ./...", true, false},
		{"go test -n ./...", false, false},
		{"go test -n=false ./...", true, false},
		{"go test -run -n ./...", true, false},
		{"go test -o out.test -c ./...", false, false},
		{"go test -list .", false, false},
		{"go test -list='' ./...", true, false},
		{"go test -list '' ./...", true, false},
		{"go test -list . -list= ./...", true, false},
		{"go test -list= -list . ./...", false, false},
		{"go test ./... -list=TestSomething", false, false},
		{"go test --list=TestSomething ./...", false, false},
		{"go test -test.list='' ./...", true, false},
		{"go test -test.list=TestSomething ./...", false, false},
		{"go test -v ./internal/waste -list .", false, false},
		{"go test -run TestList ./...", true, false},
		{"go test ./... -args -n", true, false},
		{"go test ./... -args -test.list=.", false, false},
		{"pytest tests", true, false},
		{"cd repo && python -m pytest", true, false},
		{"CI=1 npm test", true, false},
		{"pnpm test", true, false},
		{"yarn test", true, false},
		{"cargo test", true, false},
		{"mvn test", true, false},
		{"./gradlew test", true, false},
		{"jest", true, false},
		{"npx --no-install vitest run", true, false},
		{"make test", true, false},
		{"dotnet test", true, false},
		{"env CI=1 /usr/bin/pytest", true, false},
		{"echo 'go test ./...'", false, false},
		{"pytest --help", false, false},
		{"go test ./... || true", false, false},
		{"cd repo || go test ./...", false, false},
		{"set -n; go test ./...", false, false},
		{"pytest --collect-only", false, false},
		{"jest --listTests", false, false},
		{"vitest list", false, false},
		{"cargo test --no-run", false, false},
		{"go test ./... | tee log", false, true},
		{"go test ./... > /dev/null", true, false},
		{"go test ./... > results.txt", true, true},
		{"go test ./... &", false, false},
		{"git show HEAD", false, false},
		{"git restore -- file", false, true},
		{"git -C repo restore -- file.go", false, true},
		{"git --no-pager -C 'some repo' -c core.quotePath=false --git-dir=.git --work-tree . checkout -- file.go", false, true},
		{"git --git-dir .git restore -- file.go", false, true},
		{"git --config-env=core.editor=EDITOR --namespace local --exec-path=/usr/bin switch work", false, true},
		{"git -C restore show HEAD", false, false},
		{"git -c alias.show=restore show HEAD", false, false},
		{"git -C=repo restore -- file.go", false, false},
		{"git --exec-path restore -- file.go", false, false},
		{"git --help restore", false, false},
		{"git -C . stash list", false, false},
		{"git -C . stash show -p stash@{0}", false, false},
		{"git -C . stash push -m wip", false, true},
		{"git -C . stash", false, true},
		{"git -C . apply --check patch.diff", false, false},
		{"git -C . apply --stat patch.diff", false, false},
		{"git -C . apply --check --apply patch.diff", false, true},
		{"git -C . apply -- --check", false, true},
		{"git -C . clean -nd", false, false},
		{"git -C . clean -e*.json -fd", false, true},
		{"git -C . rm -n file.go", false, false},
		{"git -C . mv --dry-run a.go b.go", false, false},
		{"sed -i 's/a/b/' file", false, true},
		{"gofmt -w main.go", false, true},
	} {
		t.Run(tc.source, func(t *testing.T) {
			test, mutation := inspectShell(tc.source)
			if test != tc.test || mutation != tc.mutation {
				t.Errorf("test=%v mutation=%v, want test=%v mutation=%v", test, mutation, tc.test, tc.mutation)
			}
		})
	}
}

func TestBashTestOutcome(t *testing.T) {
	for _, tc := range []struct {
		content, metadata string
		toolError         bool
		want              testOutcome
	}{
		{`"ok"`, "", false, testPassed},
		{`"mentions exit code 3 within normal output"`, "", false, testPassed},
		{`"Command exited with code 3"`, "", false, testFailed},
		{`[{"type":"text","text":"Exit status: 7"}]`, "", false, testFailed},
		{`"Exit code 3"`, `{"exitCode":0}`, false, testPassed},
		{`"ok"`, `{"exitCode":2}`, false, testFailed},
		{`"ok"`, `{"interrupted":true}`, true, testUnknown},
		{`"ok"`, `{"backgroundTaskId":"b1","exitCode":0}`, false, testUnknown},
		{`"ok"`, "", true, testFailed},
	} {
		got := bashCompletion(json.RawMessage(tc.content), json.RawMessage(tc.metadata), &tc.toolError).Outcome
		if got != tc.want {
			t.Errorf("outcome(%s, %s, %v) = %d, want %d", tc.content, tc.metadata, tc.toolError, got, tc.want)
		}
	}
	if got := bashCompletion(nil, nil, nil).Outcome; got != testUnknown {
		t.Errorf("missing completion evidence = %d, want unknown", got)
	}
	if got := bashCompletion(json.RawMessage(`""`), nil, nil).Outcome; got != testPassed {
		t.Errorf("empty completed output = %d, want passed", got)
	}
}
