from pathlib import Path
import shutil
import subprocess
import unittest


ROOT = Path(__file__).parent


class CompletionTests(unittest.TestCase):
    def test_bash_flag_prefixes_and_filename_fallback(self):
        for shell in dict.fromkeys(("/bin/bash", shutil.which("bash"))):
            for prefix, expected in (("--rec", "--recursive"), ("--up", "--update"),
                                     ("--ver", "--verbose"),
                                     ("--dry", "--dry-run"), ("--check", "--check-gpu"),
                                     ("--", "--recursive\n--update\n--verbose\n--dry-run\n--check-gpu\n--tier"), ("file name", ""),
                                     ("--tier=d", "--tier=detail"),
                                     ("--unknown", ""), ("", "")):
                with self.subTest(shell=shell, prefix=prefix):
                    result = subprocess.run([shell, "-c", '''
source "$1"
COMP_WORDS=(vcompress "$2")
COMP_CWORD=1
_vcompress_complete
if (( ${#COMPREPLY[@]} )); then printf '%s\\n' "${COMPREPLY[@]}"; fi
''', "test", str(ROOT / "completions/vcompress.bash"), prefix],
                                            capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.strip(), expected)
            registration = subprocess.check_output([shell, "-c", 'source "$1"; complete -p vcompress',
                                                    "test", str(ROOT / "completions/vcompress.bash")], text=True)
            self.assertIn("-o default", registration)

    def test_bash_tier_value_completion(self):
        result = subprocess.run(["/bin/bash", "-c", """
source "$1"
COMP_WORDS=(vcompress --tier b)
COMP_CWORD=2
_vcompress_complete
printf '%s\n' "${COMPREPLY[@]}"
""", "test", str(ROOT / "completions/vcompress.bash")], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), "balanced")

    @unittest.skipUnless(shutil.which("zsh"), "Zsh not installed")
    def test_zsh_registration_flags_and_file_completion(self):
        result = subprocess.run([shutil.which("zsh"), "-f", "-c", '''
autoload -Uz compinit
compinit -D -u
source "$1"
[[ "${_comps[vcompress]}" == _vcompress ]] || exit 1
_arguments() { printf '%s\\n' "$@"; }
_vcompress
''', "test", str(ROOT / "completions/vcompress.zsh")], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("--recursive[", result.stdout)
        self.assertIn("--update[", result.stdout)
        self.assertIn("--verbose[", result.stdout)
        self.assertIn("--dry-run[", result.stdout)
        self.assertIn("--check-gpu[", result.stdout)
        self.assertIn(":_files", result.stdout)


if __name__ == "__main__":
    unittest.main()
