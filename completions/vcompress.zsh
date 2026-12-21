autoload -Uz compinit
(( $+functions[compdef] )) || compinit

_vcompress() {
  _arguments \
    '--autocomplete[Print shell completion script]:shell:(bash zsh fish)' \
    '--tier[Select H.264 encoding tier]:tier:(compact balanced detail)' \
    '--multi-gpu[Encode on multiple GPUs in 20-second segments]' \
    '--multigpu[Set multi-GPU segment duration]:duration:' \
    '--recursive[Include subdirectories]' \
    '--remux[Copy .ts video and audio to MP4 without re-encoding]' \
    '--update[Download and verify the latest release binary]' \
    '--fast[Prioritize encoding speed]' \
    '--verbose[Show full FFmpeg logs and per-file details]' \
    '--dry-run[List compression candidates and estimated savings without encoding]' \
    '--check-gpu[Test hardware video decode, scaling, and encode]' \
    '--version[Show the installed version]' \
    '-h[Show usage]' \
    '--help[Show usage]' \
    '1:video file or directory:_files'
}

compdef _vcompress vcompress
