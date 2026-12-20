"""Builds tests/driver/ring_test.c against the live capture driver's ring code
(src/driver/simmcap/simmcap_ring.h) and runs it under AddressSanitizer and
UndefinedBehaviorSanitizer (rule 342)."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class DriverRingTests(unittest.TestCase):
    def test_ring_matches_model(self):
        cc = shutil.which('cc') or shutil.which('gcc') or shutil.which('clang')
        if not cc:
            self.skipTest('no C compiler')
        with tempfile.TemporaryDirectory() as tmp:
            exe = Path(tmp) / 'ring_test'
            subprocess.run([cc, '-std=c11', '-Wall', '-Wextra', '-Werror', '-O1',
                            '-fsanitize=address,undefined', '-fno-sanitize-recover=all',
                            '-I', str(ROOT / 'src/driver/simmcap'),
                            str(ROOT / 'tests/driver/ring_test.c'), '-o', str(exe)], check=True)
            out = subprocess.run([str(exe)], check=True, capture_output=True, text=True).stdout
        self.assertIn('split writes ok', out)
        self.assertIn('ring ok: 200 rounds', out)


if __name__ == '__main__':
    unittest.main()
