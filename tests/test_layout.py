"""Layout guard positives and root-clutter negative controls."""
import importlib.util
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('layout', Path(__file__).resolve().parents[1] / 'scripts/check_layout.py')
layout = importlib.util.module_from_spec(spec)
spec.loader.exec_module(layout)

class LayoutTests(unittest.TestCase):
    def test_existing_structure(self):
        self.assertEqual([], layout.violations(['README.md', 'src/app/main.go', 'docs/release-notes/3.2.9.md']))
    def test_root_clutter(self):
        self.assertEqual(['debug.log', 'main.go'], layout.violations(['main.go', 'debug.log']))
    def test_tracked_generated_outputs(self):
        self.assertEqual(['build/app.exe', 'dist/source.zip'], layout.violations(['build/app.exe', 'dist/source.zip']))
    def test_new_directory_needs_decision(self):
        self.assertEqual(['misc/scratch.txt'], layout.violations(['misc/scratch.txt']))
    def test_isolated_replication_package(self):
        self.assertEqual([], layout.violations(['internal/continuousrepl/checkpoint.go',
                                                'internal/continuousrepl/checkpoint_test.go']))
        bad = ['internal/scratch.go', 'internal/other/main.go',
               'internal/continuousrepl/debug.log', 'internal/continuousrepl/misc/other.go']
        self.assertEqual(sorted(bad), layout.violations(bad))

    def test_volume_lab_sources(self):
        lab = 'tests/volumelab/'
        self.assertEqual([], layout.violations([lab + name for name in (
            'fixture_windows.go', 'raw_windows_test.go', 'writer/Writer.cs',
            'driver/WDK.csproj', 'driver/packages.lock.json', 'driver/capture.c',
            'driver/lab.h', 'driver/guest.ps1')]))
        bad = [lab + name for name in (
            'driver/labtarget.h', 'driver/SimmVolLab.sys', 'driver/installed.json',
            'driver/SimmVolLab.PDB', 'driver/obj/config.c', 'driver/test.cer',
            'test.pfx', 'run.vhdx', 'writer/Writer.exe', 'logs/smoke_windows_test.go',
            'capture.crq', 'writer.go', 'raw_test.go')]
        self.assertEqual(sorted(bad), layout.violations(bad))

    def test_guest_tests_stay_opt_in(self):
        lab = 'tests/volumelab/sample_windows_test.go'
        pair = 'src/app/continuousrepl_volume_windows_test.go'
        with TemporaryDirectory() as directory:
            root = Path(directory)
            for name in [lab, pair]:
                (root / name).parent.mkdir(parents=True)
            (root / lab).write_bytes(b'//go:build windows && amd64 && simm_volume_lab\r\n\n')
            (root / pair).write_bytes(b'//go:build windows && amd64 && simm_repl_lab && simm_volume_lab\n\n')
            self.assertEqual([], layout.lab_header_violations(root, [lab, pair, 'src/app/main.go']))
            for line in [b'package example', b'//go:build windows && amd64',
                         b'//go:build windows || simm_volume_lab']:
                (root / lab).write_bytes(line + b'\n\n')
                self.assertEqual([lab], layout.lab_header_violations(root, [lab, pair]))
            (root / pair).write_bytes(b'//go:build windows && amd64 && simm_volume_lab\n\n')
            self.assertEqual([pair], layout.lab_header_violations(root, [pair]))
            joint = 'src/app/continuousrepl_volume_pair_windows_test.go'
            (root / joint).write_bytes(b'//go:build windows && amd64 && simm_repl_lab\n\n')
            self.assertEqual(sorted([pair, joint]), layout.lab_header_violations(root, [joint, pair]))
            (root / joint).write_bytes(b'//go:build windows && amd64 && simm_repl_lab && simm_volume_lab\n\n')
            self.assertEqual([], layout.lab_header_violations(root, [joint]))

    def test_volume_lab_archive_guard(self):
        # No Git metadata in an extracted archive. Use only text fixtures.
        with TemporaryDirectory() as directory, patch.object(layout, 'ROOT', Path(directory)):
            lab = layout.ROOT / 'tests/volumelab'
            lab.mkdir(parents=True)
            (lab / 'labtarget.h').write_text('generated')
            with self.assertRaisesRegex(SystemExit, 'tests/volumelab/labtarget.h'):
                layout.main()
            (lab / 'labtarget.h').rename(lab / 'sample_windows.go')
            with self.assertRaisesRegex(SystemExit, 'tests/volumelab/sample_windows.go'):
                layout.main()

if __name__ == '__main__':
    unittest.main()
