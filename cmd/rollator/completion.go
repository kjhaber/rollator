package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kjhaber/rollator/internal/plan"
)

const completionUsage = `rollator completion: print a shell completion script.

Usage:
  rollator completion bash|zsh|fish

The script completes subcommands, flags, demo files, and step ids and
names after --step and --include. It asks rollator for the steps.

  # bash, in ~/.bashrc
  eval "$(rollator completion bash)"

  # zsh, in ~/.zshrc, after compinit
  eval "$(rollator completion zsh)"

  # fish
  rollator completion fish > ~/.config/fish/completions/rollator.fish
`

func completionCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stderr, completionUsage)
		return 2
	}
	var script string
	switch args[0] {
	case "bash":
		script = bashCompletion
	case "zsh":
		script = zshCompletion
	case "fish":
		script = fishCompletion
	default:
		fmt.Fprintf(stderr, "rollator: completion: want bash, zsh or fish, not %q\n", args[0])
		return 2
	}
	fmt.Fprint(stdout, script)
	return 0
}

// completeSteps lists step ids and names for the completion scripts.
// A name that is already the id is listed once. The title is the
// description, on the same line, after a tab.
func completeSteps(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "rollator: usage: rollator __complete-steps DEMO.md")
		return 2
	}
	path := args[0]
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	p, err := plan.Parse(path, src)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	seen := map[string]bool{}
	for _, s := range p.Steps {
		writeStepWord(stdout, seen, s.ID, s.Title)
		writeStepWord(stdout, seen, s.Name, s.Title)
	}
	return 0
}

func writeStepWord(w io.Writer, seen map[string]bool, word, title string) {
	if word == "" || seen[word] {
		return
	}
	seen[word] = true
	fmt.Fprintf(w, "%s\t%s\n", word, oneLine(title))
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

const bashCompletion = `# bash completion for rollator.
# Install: eval "$(rollator completion bash)"
_rollator() {
  local cur prev cmd i
  COMPREPLY=()
  cur="${COMP_WORDS[COMP_CWORD]}"
  prev="${COMP_WORDS[COMP_CWORD-1]}"

  cmd=""
  for ((i = 1; i < COMP_CWORD; i++)); do
    case "${COMP_WORDS[i]}" in
      step|run|list|cleanup|exec|completion)
        cmd="${COMP_WORDS[i]}"
        break
        ;;
    esac
  done

  if [[ "$prev" == "--step" || "$prev" == "--include" ]]; then
    _rollator_steps "$cur" ""
    return 0
  fi
  if [[ "$cur" == --step=* || "$cur" == --include=* ]]; then
    _rollator_steps "${cur#*=}" "${cur%%=*}"
    return 0
  fi

  case "$prev" in
    -C|--timeout|--report-json|--report-junit|--report-md)
      return 0
      ;;
  esac

  if [[ "$cur" == -* ]]; then
    local flags
    case "$cmd" in
      exec) flags="--step --help" ;;
      run) flags="-C --strict --timeout --report-json --report-junit --report-md --update --include --help" ;;
      step) flags="-C --strict --timeout --report-json --report-junit --report-md --no-tmux --no-times --include --help" ;;
      cleanup) flags="-C --strict --timeout --help" ;;
      *) flags="--help --version" ;;
    esac
    COMPREPLY=($(compgen -W "$flags" -- "$cur"))
    return 0
  fi

  if [[ -z "$cmd" ]]; then
    COMPREPLY=($(compgen -W "step run list cleanup exec completion" -- "$cur"))
    _rollator_files "$cur"
    return 0
  fi
  if [[ "$cmd" == "completion" ]]; then
    COMPREPLY=($(compgen -W "bash zsh fish" -- "$cur"))
    return 0
  fi
  _rollator_files "$cur"
}

# _rollator_steps asks rollator for ids and names. flag is set when the
# user is completing --step= or --include=, so the match keeps the flag.
_rollator_steps() {
  local cur="$1" flag="$2" demo="" w id
  for w in "${COMP_WORDS[@]}"; do
    case "$w" in
      *.md|*.markdown) demo=$w ;;
    esac
  done
  [[ -n "$demo" && -f "$demo" ]] || return 0
  while IFS=$'\t' read -r id _; do
    [[ -n "$id" && "$id" == "$cur"* ]] || continue
    if [[ -n "$flag" ]]; then
      COMPREPLY+=("${flag}=${id}")
    else
      COMPREPLY+=("$id")
    fi
  done < <("${COMP_WORDS[0]}" __complete-steps "$demo" 2>/dev/null)
}

_rollator_files() {
  local cur="$1" f
  local IFS=$'\n'
  for f in $(compgen -f -- "$cur"); do
    if [[ -d "$f" || "$f" == *.md || "$f" == *.markdown ]]; then
      COMPREPLY+=("$f")
    fi
  done
}

complete -o filenames -F _rollator rollator
`

const zshCompletion = `#compdef rollator
# zsh completion for rollator.
# Install, after compinit: eval "$(rollator completion zsh)"
# Completed blocks are bash. Eval under zsh only if the step allows it.

_rollator() {
  local cur prev cmd i
  cur=${words[CURRENT]}
  prev=${words[CURRENT-1]}

  cmd=""
  for ((i = 2; i < CURRENT; i++)); do
    case ${words[i]} in
      -*) ;;
      *) cmd=${words[i]}; break ;;
    esac
  done

  if [[ $prev == --step || $prev == --include ]]; then
    _rollator_steps "$cur" ""
    return
  fi
  if [[ $cur == --step=* || $cur == --include=* ]]; then
    _rollator_steps "${cur#*=}" "${cur%%=*}"
    return
  fi

  case $prev in
    -C|--timeout|--report-json|--report-junit|--report-md)
      _files
      return
      ;;
  esac

  if [[ $cur == -* ]]; then
    local -a flags
    case $cmd in
      exec) flags=(--step --help) ;;
      run) flags=(-C --strict --timeout --report-json --report-junit --report-md --update --include --help) ;;
      step) flags=(-C --strict --timeout --report-json --report-junit --report-md --no-tmux --no-times --include --help) ;;
      cleanup) flags=(-C --strict --timeout --help) ;;
      *) flags=(--help --version) ;;
    esac
    compadd -- "${flags[@]}"
    return
  fi

  if [[ -z $cmd ]]; then
    local -a cmds
    cmds=(
      'step:step through a demo interactively'
      'run:run every step without stopping'
      'list:show the steps'
      'cleanup:run cleanup from an earlier run'
      'exec:print a step of commands to eval'
      'completion:print a shell completion script'
    )
    _describe 'command' cmds
    _files -g '*.md *.markdown'
    return
  fi
  if [[ $cmd == completion ]]; then
    compadd -- bash zsh fish
    return
  fi
  _files -g '*.md *.markdown'
}

_rollator_steps() {
  local cur="$1" flag="$2" demo="" w id title
  local -a matches descs
  for w in "${words[@]}"; do
    if [[ $w == *.md || $w == *.markdown ]]; then
      demo=$w
    fi
  done
  [[ -n $demo && -f $demo ]] || return 0
  while IFS=$'\t' read -r id title; do
    [[ -n $id ]] || continue
    [[ -z $cur || $id == $cur* ]] || continue
    title=${title//:/ -}
    if [[ -n $flag ]]; then
      matches+=("${flag}=${id}")
    else
      matches+=("$id")
    fi
    descs+=("$title")
  done < <("${words[1]}" __complete-steps "$demo" 2>/dev/null)
  (( ${#matches} )) || return 0
  compadd -d descs -- "${matches[@]}"
}

if [[ ${funcstack[1]-} != _rollator ]]; then
  compdef _rollator rollator
fi
`

const fishCompletion = `# fish completion for rollator.
# Install: rollator completion fish > ~/.config/fish/completions/rollator.fish

function __rollator_steps
    set -l demo ""
    for t in (commandline -opc)
        switch $t
            case '*.md' '*.markdown'
                set demo $t
        end
    end
    if test -z "$demo"
        return
    end
    if not test -f "$demo"
        return
    end
    set -l parts (commandline -opc)
    "$parts[1]" __complete-steps "$demo" 2>/dev/null
end

complete -c rollator -n "__fish_use_subcommand" -a "step" -d "Step through a demo interactively"
complete -c rollator -n "__fish_use_subcommand" -a "run" -d "Run every step without stopping"
complete -c rollator -n "__fish_use_subcommand" -a "list" -d "Show the steps"
complete -c rollator -n "__fish_use_subcommand" -a "cleanup" -d "Run cleanup from an earlier run"
complete -c rollator -n "__fish_use_subcommand" -a "exec" -d "Print a step's commands to eval"
complete -c rollator -n "__fish_use_subcommand" -a "completion" -d "Print a completion script"
complete -c rollator -n "__fish_seen_subcommand_from completion" -a "bash zsh fish" -d "Shell"
complete -c rollator -n "__fish_seen_subcommand_from exec" -l step -d "Step whose commands to print" -r -a "(__rollator_steps)"
complete -c rollator -n "__fish_seen_subcommand_from step run" -l include -d "Step to include" -r -a "(__rollator_steps)"
complete -c rollator -n "__fish_seen_subcommand_from step run cleanup" -s C -d "Directory to run commands from" -r
complete -c rollator -n "__fish_seen_subcommand_from step run" -l strict -d "Fail if a step is unchecked or manual"
complete -c rollator -n "__fish_seen_subcommand_from step run" -l timeout -d "Timeout for blocks that do not set one" -r
complete -c rollator -n "__fish_seen_subcommand_from step run" -l report-json -d "Write a JSON report" -r -F
complete -c rollator -n "__fish_seen_subcommand_from step run" -l report-md -d "Write a short Markdown report" -r -F
complete -c rollator -n "__fish_seen_subcommand_from step run" -l report-junit -d "Write a JUnit report" -r -F
complete -c rollator -n "__fish_seen_subcommand_from step" -l no-tmux -d "Run the shell hidden"
complete -c rollator -n "__fish_seen_subcommand_from step" -l no-times -d "Start with timestamps hidden"
complete -c rollator -n "__fish_seen_subcommand_from run" -l update -d "Rewrite expect blocks that failed"
complete -c rollator -n "__fish_seen_subcommand_from step run list cleanup exec" -a "(__fish_complete_suffix .md)" -d "Demo"
`
