import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import qualify_provider_artifact as qualify


class QualificationEvidenceTests(unittest.TestCase):
    def test_prefix_must_resolve_inside_consumer(self):
        with tempfile.TemporaryDirectory() as tmp:
            consumer = Path(tmp) / 'consumer'
            prefix = consumer / 'prefix'
            prefix.mkdir(parents=True)
            self.assertEqual(qualify.consumer_prefix({'path': str(prefix)}, consumer), prefix.resolve(strict=True))
            with self.assertRaisesRegex(RuntimeError, 'escapes consumer'):
                qualify.consumer_prefix({'path': str(consumer)}, consumer)
            with self.assertRaisesRegex(RuntimeError, 'escapes consumer'):
                qualify.consumer_prefix({'path': tmp}, consumer)

    def test_timeout_is_a_qualification_failure(self):
        with patch.object(qualify.signed, '_run', side_effect=qualify.subprocess.TimeoutExpired('rcc', 1)):
            with self.assertRaisesRegex(RuntimeError, 'timed out'):
                qualify.run('rcc', ['env', 'exec'], {})

    def test_manifest_keeps_robot_relative_environment_config(self):
        with tempfile.TemporaryDirectory() as tmp:
            robot = Path(tmp) / 'robot.yaml'
            robot.write_text('environmentConfigs: [conda.yaml]\n')
            (robot.parent / 'conda.yaml').write_text('dependencies: [python=3.12]\n')
            self.assertEqual(qualify.publish_input(robot), ['--robot', str(robot.resolve())])
            package = robot.with_name('package.yaml')
            package.write_text('dependencies: {}\n')
            self.assertEqual(qualify.publish_input(package), ['--environment', str(package.resolve())])

    def test_missing_or_skipped_evidence_is_rejected(self):
        for value in ({}, {'exitCode': 0, 'skipped': True}, {'exitCode': 0, 'status': 'skipped'}, {'exitCode': False}, []):
            with self.subTest(value=value), self.assertRaises(RuntimeError):
                qualify.evidence(json.dumps(value), 'execution', {'exitCode': 0})

    def test_acquisition_receipt_must_match_and_be_complete(self):
        good = {'artifactDigest': 'sha256:test', 'trustAttachmentsConsumed': True,
                'materializationId': 'materialization', 'path': '/prefix',
                'trustCarrierPath': '/trust', 'cacheHit': 'local-materialization'}
        self.assertEqual(qualify.acquire_evidence(json.dumps(good), 'sha256:test'), good)
        with self.assertRaisesRegex(RuntimeError, 'cold acquisition'):
            qualify.acquire_evidence(json.dumps(good), 'sha256:test', cold=True)
        for key in good:
            changed = dict(good)
            changed.pop(key)
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                qualify.acquire_evidence(json.dumps(changed), 'sha256:test')
        with self.assertRaises(RuntimeError):
            qualify.acquire_evidence(json.dumps(good), 'sha256:other')


if __name__ == '__main__':
    unittest.main()
