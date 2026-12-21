_vcompress_complete() {
  local current="${COMP_WORDS[COMP_CWORD]}" option
  COMPREPLY=()
  if (( COMP_CWORD > 0 )) && [[ "${COMP_WORDS[COMP_CWORD-1]}" == --tier ]]; then
    for option in compact balanced detail; do
      [[ "$option" != "$current"* ]] || COMPREPLY+=("$option")
    done
  elif (( COMP_CWORD > 0 )) && [[ "${COMP_WORDS[COMP_CWORD-1]}" == --autocomplete ]]; then
    for option in bash zsh fish; do
      [[ "$option" != "$current"* ]] || COMPREPLY+=("$option")
    done
  elif [[ "$current" == --autocomplete=* ]]; then
    for option in bash zsh fish; do
      [[ "--autocomplete=$option" != "$current"* ]] || COMPREPLY+=("--autocomplete=$option")
    done
  elif [[ "$current" == --tier=* ]]; then
    for option in compact balanced detail; do
      [[ "--tier=$option" != "$current"* ]] || COMPREPLY+=("--tier=$option")
    done
  elif [[ "$current" == -* ]]; then
    for option in --multi-gpu --multigpu --recursive --remux --update --fast --verbose --dry-run --check-gpu --tier --autocomplete --version --help -h; do
      [[ "$option" != "$current"* ]] || COMPREPLY+=("$option")
    done
  fi
  return 0
}

complete -o bashdefault -o default -F _vcompress_complete vcompress
