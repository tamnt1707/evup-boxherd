#!/bin/sh
# A stand-in for Claude Code. The prompt chooses the behaviour. What it was
# given is recorded next to it.
dir=$(dirname "$0")

case "$1" in
--version)
	cat "$dir/version" 2>/dev/null || echo "2.1.300 (Claude Code)"
	exit 0
	;;
auth)
	if [ "$2" = logout ]; then
		echo logout >>"$dir/logouts"
		[ -e "$dir/stays-logged-in" ] || : >"$dir/logged-out"
		exit 0
	fi
	if [ -e "$dir/logged-out" ]; then echo '{"loggedIn":false}'; else echo '{"loggedIn":true}'; fi
	exit 0
	;;
esac

echo "$*" >>"$dir/args"
env >"$dir/env"
prompt=$(cat)

case "$*" in
*"--output-format json"*) # the test prompt of setup
	if [ -e "$dir/logged-out" ] && [ -z "$CLAUDE_CODE_OAUTH_TOKEN" ]; then
		echo '{"is_error":true,"result":"Not logged in. Please run /login"}'
		exit 1
	fi
	case "$CLAUDE_CODE_OAUTH_TOKEN" in
	*rejected*)
		echo '{"is_error":true,"result":"API Error: 401 authentication_error"}'
		exit 1
		;;
	esac
	echo '{"is_error":false,"result":"OK"}'
	exit 0
	;;
esac

session=""
previous=""
model=default
for arg in "$@"; do
	if [ "$previous" = "--model" ]; then model=$arg; fi
	if [ "$previous" = "--resume" ]; then session=$arg; fi
	previous=$arg
done
if [ -z "$session" ]; then
	session="session-$$"
	echo "$prompt" >"$dir/$session"
fi
echo "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"$session\",\"model\":\"claude-$model-test\"}"

result() { # is_error, text, denials
	echo "{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"$session\",\"is_error\":$1,\"result\":\"$2\",\"permission_denials\":[$3]}"
}

case "$prompt" in
*FAIL*) result true "API Error: overloaded" ;;
*EXPIRED*) result true "API Error: 401 authentication_error" ;;
*SIGNEDOUT*) result true "Not logged in · Please run /login" ;;
*CRASH*)
	echo "boom $CLAUDE_CODE_OAUTH_TOKEN" >&2
	exit 2
	;;
*LOST*) kill -9 $$ ;;
*SILENT*) exit 0 ;;
*SLEEP*)
	trap 'exit 130' INT TERM
	while [ ! -e "$dir/wake" ]; do sleep 0.1; done
	result false "woke up" ""
	;;
*DENY*) result false "partly done" '{"tool_name":"Bash","tool_input":{"command":"rm -rf build"}}' ;;
*HUGE*) result false "$(head -c 100000 /dev/zero | tr '\0' a)END" "" ;;
*LEAK*) result false "the token is $CLAUDE_CODE_OAUTH_TOKEN" "" ;;
*)
	echo '{"type":"assistant","message":{"content":[{"type":"text","text":"working on it"},{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}'
	echo '{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"no such file"}]}}'
	result false "first prompt was: $(head -n 1 "$dir/$session")" ""
	;;
esac
