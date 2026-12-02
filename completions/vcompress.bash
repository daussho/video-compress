_vcompress_complete() {
  local current="${COMP_WORDS[COMP_CWORD]}" option
  COMPREPLY=()
  if (( COMP_CWORD > 0 )) && [[ "${COMP_WORDS[COMP_CWORD-1]}" == --tier ]]; then
    for option in compact balanced detail; do
      [[ "$option" != "$current"* ]] || COMPREPLY+=("$option")
    done
  elif [[ "$current" == --tier=* ]]; then
    for option in compact balanced detail; do
      [[ "--tier=$option" != "$current"* ]] || COMPREPLY+=("--tier=$option")
    done
  elif [[ "$current" == -* ]]; then
    for option in --recursive --update --verbose --dry-run --check-gpu --tier --version --help -h; do
      [[ "$option" != "$current"* ]] || COMPREPLY+=("$option")
    done
  fi
  return 0
}

complete -o bashdefault -o default -F _vcompress_complete vcompress
