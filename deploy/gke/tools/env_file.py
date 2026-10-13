"""Strict dotenv reader: values are literal data, never shell code or expansions."""
import re
from pathlib import Path


def read_env(path):
    result = {}
    for number, line in enumerate(Path(path).read_text(encoding="utf-8").splitlines(), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        match = re.fullmatch(r"([A-Z][A-Z0-9_]*)=(.*)", line)
        if not match or match[1] in result:
            raise ValueError(f"Invalid or duplicate dotenv key on line {number}")
        key, value = match.groups()
        value = value.strip()
        if value.startswith(("'", '"')):
            if len(value) < 2 or value[-1] != value[0]:
                raise ValueError(f"Unclosed literal dotenv value on line {number}")
            value = value[1:-1]
        if "\x00" in value:
            raise ValueError(f"Invalid dotenv value on line {number}")
        result[key] = value
    return result
