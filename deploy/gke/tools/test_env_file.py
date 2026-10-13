"""Reader-only regression checks; never contact Kubernetes or execute a shell."""
import tempfile
import unittest
from pathlib import Path

from env_file import read_env


class LiteralEnvReaderTests(unittest.TestCase):
    def read(self, source):
        with tempfile.TemporaryDirectory() as directory:
            filename = Path(directory) / "fixture.env"
            filename.write_text(source, encoding="utf-8")
            return read_env(filename)

    def test_malicious_shell_and_python_values_remain_literal(self):
        with tempfile.TemporaryDirectory() as directory:
            marker = Path(directory) / "must-not-exist"
            values = {
                "SUBSTITUTION": f"$(touch {marker})",
                "BACKTICKS": f"`touch {marker}`",
                "SEPARATOR": f"value; touch {marker}",
                "PYTHON": f"__import__('pathlib').Path('{marker}').write_text('executed')",
                "EXPANSION": "$HOME/${USER}/$(id)",
                "REDIRECT": f"value > {marker}",
                "ESCAPED_NEWLINE": r"first\nSECOND_KEY=still-literal",
            }
            filename = Path(directory) / "fixture.env"
            filename.write_text("\n".join(f"{key}={value}" for key, value in values.items()), encoding="utf-8")
            self.assertEqual(read_env(filename), values)
            self.assertFalse(marker.exists(), "dotenv data was executed")

    def test_quotes_whitespace_equals_comments_and_empty_values(self):
        values = self.read("""# ignored
  EMPTY=
DOUBLE="  literal $HOME # value=with=equals  "
SINGLE='`id` $(whoami)'
RAW=token#literal=value
""")
        self.assertEqual(values, {"EMPTY": "", "DOUBLE": "  literal $HOME # value=with=equals  ", "SINGLE": "`id` $(whoami)", "RAW": "token#literal=value"})

    def test_rejects_duplicate_or_invalid_keys_unclosed_quotes_and_nul(self):
        for source in ["KEY=first\nKEY=second", "export KEY=value", "lowercase=value", "A-B=value", " KEY =value", "KEY='unclosed", 'KEY="unclosed', "KEY=secret\x00value"]:
            with self.subTest(source=source):
                with self.assertRaises(ValueError) as error:
                    self.read(source)
                self.assertNotIn("secret", str(error.exception))

    def test_rejects_actual_multiline_quoted_values(self):
        with self.assertRaises(ValueError):
            self.read('KEY="first\nSECOND_KEY=second"')


if __name__ == "__main__":
    unittest.main()
