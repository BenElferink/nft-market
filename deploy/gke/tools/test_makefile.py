"""Local Make argv regression checks; only the read-only infra-plan recipe runs."""
import json
import shlex
import shutil
import subprocess
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[3]


@unittest.skipUnless(shutil.which("make"), "make is unavailable")
class MakefileTests(unittest.TestCase):
    def test_quote_preserves_spaces_single_quotes_and_shell_punctuation_as_argv(self):
        values = ["/tmp/operator's backend.env", "/tmp/a'; printf injected; #.env", "/tmp/`printf injected`.env", "/tmp/path with spaces.env"]
        for filename in values:
            with self.subTest(filename=filename):
                result = subprocess.run(["make", "--no-print-directory", "--dry-run", "infra-plan", "ENV_FILE=" + filename], cwd=ROOT, text=True, capture_output=True, check=True)
                argv = shlex.split(result.stdout.strip())
                self.assertEqual(argv[argv.index("--env-file") + 1], filename)
                self.assertEqual(argv[:3], ["python3", "deploy/gke/tools/operations.py", "infra-plan"])

    def test_shell_punctuation_cannot_escape_read_only_plan_recipe(self):
        result = subprocess.run(["make", "--no-print-directory", "infra-plan", "ENV_FILE=/tmp/a'; printf injected; #.env"], cwd=ROOT, text=True, capture_output=True, check=True)
        plan = json.loads(result.stdout)
        self.assertEqual(plan["apiHost"], "api.aggro.pro")
        self.assertNotIn("injected", result.stdout)

    def test_requested_version_and_architectures_are_independent_operator_args(self):
        result = subprocess.run(["make", "--no-print-directory", "--dry-run", "release", "VERSION=v1.2.3", "PLATFORM=linux/amd64", "PLATFORMS=linux/arm64,linux/amd64", "BUILD_TIMEOUT_SECONDS=1801"], cwd=ROOT, text=True, capture_output=True, check=True)
        argv = shlex.split(result.stdout.strip())
        self.assertEqual(argv[argv.index("--version") + 1], "v1.2.3")
        self.assertEqual(argv[argv.index("--platform") + 1], "linux/amd64")
        self.assertEqual(argv[argv.index("--platforms") + 1], "linux/arm64,linux/amd64")
        self.assertEqual(argv[argv.index("--build-timeout-seconds") + 1], "1801")
        self.assertEqual(argv[argv.index("--registry") + 1], "us-central1-docker.pkg.dev/ben-gcloud/nft-market")

    def test_restore_budget_is_forwarded_literally_with_independent_backup_default(self):
        for timeout in [None,'1','86400',"1'; printf injected; #"]:
            args=[] if timeout is None else ['RESTORE_TIMEOUT_SECONDS='+timeout]
            with self.subTest(timeout=timeout):
                result=subprocess.run(['make','--no-print-directory','--dry-run','restore-check',*args],cwd=ROOT,text=True,capture_output=True,check=True)
                argv=shlex.split(result.stdout.strip())
                self.assertEqual(argv[argv.index('--restore-timeout-seconds')+1],'3600' if timeout is None else timeout)
                self.assertEqual(argv[argv.index('--backup-timeout-seconds')+1],'7200')

    def test_replica_variables_forward_defaults_and_independent_choices(self):
        for target in ['render','deploy-api','deploy-infra','replay-finish']:
            for overrides,expected in [([],('2','2')),(['API_REPLICAS=1'],('1','2')),
                                       (['POOLER_INSTANCES=1'],('2','1')),
                                       (['API_REPLICAS=1','POOLER_INSTANCES=1'],('1','1'))]:
                with self.subTest(target=target,overrides=overrides):
                    result=subprocess.run(['make','--no-print-directory','--dry-run',target,*overrides],cwd=ROOT,text=True,capture_output=True,check=True)
                    argv=shlex.split(result.stdout.strip())
                    self.assertEqual((argv[argv.index('--api-replicas')+1],argv[argv.index('--pooler-instances')+1]),expected)

    def test_invalid_replica_variables_remain_literal_and_are_refused(self):
        for variable,option in [('API_REPLICAS','--api-replicas'),('POOLER_INSTANCES','--pooler-instances')]:
            value="1'; printf injected; #"
            result=subprocess.run(['make','--no-print-directory','--dry-run','infra-plan',variable+'='+value],cwd=ROOT,text=True,capture_output=True,check=True)
            argv=shlex.split(result.stdout.strip())
            self.assertEqual(argv[argv.index(option)+1],value)
            result=subprocess.run(['make','--no-print-directory','infra-plan',variable+'='+value],cwd=ROOT,text=True,capture_output=True)
            self.assertNotEqual(result.returncode,0)
            self.assertNotIn('injected',result.stdout)
            self.assertIn(option,result.stderr)

    def test_build_timeout_value_is_literal_argv(self):
        value="1'; printf injected; #"
        result=subprocess.run(['make','--no-print-directory','--dry-run','image-build','BUILD_TIMEOUT_SECONDS='+value],cwd=ROOT,text=True,capture_output=True,check=True)
        argv=shlex.split(result.stdout.strip())
        self.assertEqual(argv[argv.index('--build-timeout-seconds')+1],value)

    def test_replay_id_and_coverage_slot_are_literal_independent_arguments(self):
        result = subprocess.run(["make", "--no-print-directory", "--dry-run", "replay-verify", "VERSION=v1.2.3", "REPLAY_ID=oct14recovery", "REPLAY_SLOT=180000000"], cwd=ROOT, text=True, capture_output=True, check=True)
        argv=shlex.split(result.stdout.strip())
        self.assertEqual(argv[argv.index('--replay-id')+1],'oct14recovery')
        self.assertEqual(argv[argv.index('--replay-slot')+1],'180000000')

    def test_operator_targets_and_profile_paths_are_literal_arguments(self):
        for target in ['deploy-infra', 'deploy-operators', 'operator-resource-report']:
            filename = "/tmp/operator's reviewed; profile.json"
            result = subprocess.run(['make', '--no-print-directory', '--dry-run', target, 'OPERATOR_RESOURCE_PROFILE=' + filename], cwd=ROOT, text=True, capture_output=True, check=True)
            argv = shlex.split(result.stdout.strip())
            self.assertEqual(argv[2], target)
            self.assertEqual(argv[argv.index('--operator-resource-profile') + 1], filename)

    def test_operator_targets_default_to_persistent_production_resource_profile(self):
        for target in ['deploy-infra', 'deploy-operators', 'operator-resource-report']:
            with self.subTest(target=target):
                result = subprocess.run(['make', '--no-print-directory', '--dry-run', target], cwd=ROOT,
                                        text=True, capture_output=True, check=True)
                argv = shlex.split(result.stdout.strip())
                self.assertEqual(argv[argv.index('--operator-resource-profile') + 1],
                                 'deploy/gke/operator-resources/production.json')

    def test_operator_lease_previous_snapshot_is_a_literal_path_argument(self):
        for filename in ["/tmp/operator's prior; snapshot.json", '/tmp/`printf injected`.json']:
            with self.subTest(filename=filename):
                result=subprocess.run(['make','--no-print-directory','--dry-run','operator-lease-report','OPERATOR_PREVIOUS_SNAPSHOT='+filename],cwd=ROOT,text=True,capture_output=True,check=True)
                argv=shlex.split(result.stdout.strip())
                self.assertEqual(argv[2],'operator-lease-report')
                self.assertEqual(argv[argv.index('--operator-previous-snapshot')+1],filename)


    def test_console_targets_keep_literal_allowlist_and_own_scope(self):
        for command in ['console-render','console-bootstrap','console-infra','console-secrets','console-image-build','console-image-push','console-release','console-migrate','deploy-console']:
            value="8.8.8.8/32'; printf injected; #"
            with self.subTest(command=command):
                result=subprocess.run(['make','--no-print-directory','--dry-run',command,'VERSION=v1.2.3','CONSOLE_OGMIOS_CIDRS='+value],cwd=ROOT,text=True,capture_output=True,check=True)
                argv=shlex.split(result.stdout.strip())
                self.assertEqual(argv[2],command)
                self.assertEqual(argv[argv.index('--console-ogmios-cidrs')+1],value)
                self.assertEqual(argv[argv.index('--console-host')+1],'console.aggro.pro')


if __name__ == "__main__":
    unittest.main()
