"""Operator regression checks with every cloud/Kubernetes subprocess mocked."""
import base64
import copy
import contextlib
import io
import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from urllib.parse import unquote, urlparse

import operations
from test_resources import arguments


def result(stdout="", returncode=0, stderr=""):
    return SimpleNamespace(stdout=stdout, returncode=returncode, stderr=stderr)


class OperatorTests(unittest.TestCase):
    def setUp(self):
        # Fail closed if a newly added operation bypasses the mock boundary.
        self.process = patch.object(operations.subprocess, "run", side_effect=AssertionError("unexpected real subprocess"))
        self.process.start()
        self.addCleanup(self.process.stop)
        self.preflight=patch.object(operations,'run_docker_preflight_command',return_value=result())
        self.preflight_calls=self.preflight.start()
        self.addCleanup(self.preflight.stop)
        self.a = arguments()

    def invoke(self, command, *args):
        with patch.object(operations.sys, "argv", ["operations.py", command, "--version", "v0.1.0", *args]), contextlib.redirect_stdout(io.StringIO()):
            return operations.main()

    def test_private_failure_withholds_stdout_stderr_and_arguments(self):
        secret = "password-very-secret-never-display"
        with patch.object(operations.subprocess, "run", return_value=result(secret, 1, secret)) as process, contextlib.redirect_stderr(io.StringIO()) as error_output:
            with self.assertRaises(RuntimeError) as failure:
                operations.run(["kubectl", "apply", "-f", "-"], data=secret, private=True)
        self.assertNotIn(secret, str(failure.exception) + error_output.getvalue())
        self.assertEqual(process.call_args.kwargs["input"], secret)
        self.assertTrue(process.call_args.kwargs["capture_output"])
        self.assertNotIn("shell", process.call_args.kwargs)

    def test_manifest_apply_uses_stdin_and_explicit_cluster(self):
        with patch.object(operations, "run", return_value=result()) as execute:
            operations.apply(self.a, [{"kind": "Secret", "stringData": {"password": "literal-secret"}}], private=True)
        call = execute.call_args
        self.assertEqual(call.args[0][:3], ["kubectl", "--context", self.a.context])
        self.assertEqual(call.args[0][-2:], ["-f", "-"])
        self.assertNotIn("literal-secret", " ".join(call.args[0]))
        self.assertTrue(call.kwargs["private"])
        self.assertEqual(json.loads(call.kwargs["data"])["items"][0]["stringData"]["password"], "literal-secret")

    def context_values(self, endpoint="203.0.113.1", ca="trusted-ca", autopilot=True):
        return [{"name": "aggro", "autopilot": {"enabled": autopilot}, "endpoint": "203.0.113.1", "privateClusterConfig": {"privateEndpoint": "10.1.2.3", "masterIpv4CidrBlock": "172.16.0.0/28"}, "masterAuth": {"clusterCaCertificate": "trusted-ca"}}, {"clusters": [{"cluster": {"server": "https://" + endpoint, "certificate-authority-data": ca}}]}, {"address": "34.1.2.3"}]

    def test_context_verifies_current_endpoint_ca_and_autopilot(self):
        with patch.object(operations, "run", return_value=result(self.a.context + "\n")), patch.object(operations, "value", side_effect=self.context_values()) as values:
            operations.verify_context(self.a)
        self.assertEqual(self.a.control_plane_cidr, "172.16.0.0/28")
        self.assertEqual(self.a.gateway_ip, "34.1.2.3")
        self.assertIn("--project", values.call_args_list[0].args[0])
        self.assertIn(self.a.context, values.call_args_list[1].args[0])

    def test_context_rejects_wrong_selection_before_cloud_read(self):
        for selected, current in [("wrong", self.a.context), (self.a.context, "wrong")]:
            with self.subTest(selected=selected, current=current), patch.object(operations, "run", return_value=result(current)), patch.object(operations, "value") as values:
                with self.assertRaises(ValueError):
                    operations.verify_context(arguments(context=selected))
                values.assert_not_called()

    def test_context_rejects_host_poisoning_bad_ca_and_standard_cluster(self):
        for kwargs in [{"endpoint": "attacker.example"}, {"ca": "wrong-ca"}, {"autopilot": False}]:
            with self.subTest(kwargs=kwargs), patch.object(operations, "run", return_value=result(self.a.context)), patch.object(operations, "value", side_effect=self.context_values(**kwargs)):
                with self.assertRaises(ValueError):
                    operations.verify_context(self.a)

    def secret_env(self):
        return {"KUPO_URL": "https://kupo.example", "KUPO_API_KEY": "$(never-execute)", "OGMIOS_URL": "https://ogmios.example", "OGMIOS_API_KEY": "`never-execute`", "DB_MIGRATOR_PASSWORD": "mig/@'$(secret)" * 3, "DB_INDEXER_PASSWORD": "index:/@?#&secret" * 3, "DB_API_PASSWORD": "api:/@?#'secret" * 3,"DB_AUTHORIZER_PASSWORD":"authorizer:/@?#secret"*3}

    def test_secrets_are_namespace_scoped_url_encoded_and_never_in_argv(self):
        env = self.secret_env()
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply") as apply, patch.object(operations, "run", return_value=result(returncode=1)) as execute, contextlib.redirect_stdout(io.StringIO()) as output:
            operations.secret(self.a)
        secrets = apply.call_args_list[1].args[1]
        self.assertTrue(apply.call_args_list[1].kwargs["private"])
        self.assertEqual(len(secrets), 9)
        for role in ['migrator', 'indexer', 'api', 'authorizer']:
            secret = next(v for v in secrets if v['metadata']['name'] == 'aggro-db-' + role)
            self.assertEqual(secret['metadata']['namespace'], 'postgres')
            self.assertEqual(secret['metadata']['labels']['cnpg.io/reload'], 'true')
            self.assertEqual(secret['type'], 'kubernetes.io/basic-auth')
            self.assertEqual(secret['stringData']['username'], 'aggro_' + role)
        for command, ns, role, host in [("migrator", "postgres", "migrator", "aggro-pg-rw.postgres.svc"), ("chain-indexer", "cardano", "indexer", "aggro-pooler.postgres.svc"), ("market-indexer", "cardano", "indexer", "aggro-pooler.postgres.svc"), ("api", "public", "api", "aggro-pooler.postgres.svc"),("fee-authorizer","cardano","authorizer","aggro-pooler.postgres.svc")]:
            secret = next(v for v in secrets if v["metadata"]["name"] == "backend-" + command)
            self.assertEqual(secret["metadata"]["namespace"], ns)
            uri = urlparse(secret["stringData"]["DATABASE_URL"])
            self.assertEqual(uri.hostname, host)
            self.assertEqual(unquote(uri.password), env["DB_" + role.upper() + "_PASSWORD"])
            if role == "migrator":
                self.assertEqual(set(secret["stringData"]), {"DATABASE_URL"})
        visible = output.getvalue() + str(execute.call_args_list)
        for value in env.values():
            self.assertNotIn(value, visible)

    def test_retired_gateway_token_is_rejected(self):
        env = self.secret_env() | {"PINATA_GATEWAY_TOKEN": "retired-fixture-key"}
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply") as apply:
            with self.assertRaisesRegex(ValueError, "Unsupported backend env keys: PINATA_GATEWAY_TOKEN"):
                operations.secret(self.a)
        apply.assert_not_called()

    def test_blockfrost_emergency_values_exclude_migrator(self):
        env = self.secret_env() | {
            "BLOCKFROST_PROJECT_ID": "private-blockfrost-key",
            "BLOCKFROST_FALLBACK_UNTIL": "2030-01-01T00:30:00Z",
        }
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply") as apply, patch.object(operations, "run", return_value=result(returncode=1)) as execute, contextlib.redirect_stdout(io.StringIO()) as output:
            operations.secret(self.a)
        secrets = apply.call_args_list[1].args[1]
        permitted = {"backend-chain-indexer", "backend-market-indexer", "backend-api", "backend-fee-authorizer"}
        for secret in secrets:
            data = secret["stringData"]
            for key in ("BLOCKFROST_PROJECT_ID", "BLOCKFROST_FALLBACK_UNTIL"):
                if secret["metadata"]["name"] in permitted:
                    self.assertEqual(data[key], env[key])
                else:
                    self.assertNotIn(key, data)
        visible = output.getvalue() + str(execute.call_args_list)
        self.assertNotIn(env["BLOCKFROST_PROJECT_ID"], visible)
        self.assertNotIn(env["BLOCKFROST_FALLBACK_UNTIL"], visible)
        patches = [call for call in execute.call_args_list if call.args[0][3:5] == ["patch", "secret"]]
        self.assertEqual(len(patches), 5)
        for call in patches:
            expected = {"PINATA_GATEWAY_TOKEN": None}
            if call.args[0][5] == "backend-migrator":
                expected |= {"BLOCKFROST_PROJECT_ID": None, "BLOCKFROST_FALLBACK_UNTIL": None}
            self.assertEqual(json.loads(call.args[0][-1]), {"data": expected})
            self.assertTrue(call.kwargs["private"])

    def test_clearing_blockfrost_window_revokes_only_omitted_fields_before_rollout(self):
        env = self.secret_env() | {"BLOCKFROST_PROJECT_ID": "private-blockfrost-key", "BLOCKFROST_FALLBACK_UNTIL": ""}
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply"), patch.object(operations, "run", return_value=result()) as execute:
            operations.secret(self.a)
        secret_patches = [call for call in execute.call_args_list if call.args[0][3:5] == ["patch", "secret"]]
        self.assertEqual(len(secret_patches), 5)
        for call in secret_patches:
            argv = call.args[0]
            name = argv[5]
            body = json.loads(argv[argv.index("-p") + 1])
            expected = {"BLOCKFROST_FALLBACK_UNTIL": None, "PINATA_GATEWAY_TOKEN": None}
            if name in {"backend-migrator"}:
                expected["BLOCKFROST_PROJECT_ID"] = None
            self.assertEqual(body, {"data": expected})
            self.assertTrue(call.kwargs["private"])
            self.assertNotIn(env["BLOCKFROST_PROJECT_ID"], str(argv))
        deployment_patches = [i for i, call in enumerate(execute.call_args_list) if call.args[0][3:5] == ["patch", "deployment"]]
        self.assertEqual(len(deployment_patches), 4)
        self.assertLess(max(i for i, call in enumerate(execute.call_args_list) if call in secret_patches), min(deployment_patches))

    def test_password_rotation_rolls_workloads_with_opaque_hash_only(self):
        env = self.secret_env()
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply"), patch.object(operations, "run", return_value=result()) as execute, contextlib.redirect_stdout(io.StringIO()):
            operations.secret(self.a)
        patches = [call.args[0] for call in execute.call_args_list if call.args[0][3:5] == ["patch", "deployment"]]
        self.assertEqual(len(patches), 4)
        for argv in patches:
            body = json.loads(argv[argv.index("-p") + 1])
            revision = body["spec"]["template"]["metadata"]["annotations"]["aggro.pro/secret-revision"]
            self.assertRegex(revision, r"^[a-f0-9]{64}$")
            self.assertIn(self.a.context, argv)
            for value in env.values():
                self.assertNotIn(value, str(argv))

    def test_fee_authorizer_key_reference_is_private_after_preview_cutover(self):
        key_version = "projects/fixture/locations/global/keyRings/fees/cryptoKeys/authorizer/cryptoKeyVersions/1"
        env = self.secret_env() | {"FEE_AUTHORIZER_KMS_KEY_VERSION": key_version}
        with patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply") as apply, patch.object(operations, "run", return_value=result(returncode=1)):
            operations.secret(self.a)
        secrets = apply.call_args_list[1].args[1]
        self.assertEqual(len(secrets), 9)
        for secret in secrets:
            data = secret["stringData"]
            if secret["metadata"]["name"] == "backend-fee-authorizer":
                self.assertEqual(data["FEE_AUTHORIZER_KMS_KEY_VERSION"], key_version)
                self.assertIn("aggro_authorizer:", data["DATABASE_URL"])
            else:
                self.assertNotIn("FEE_AUTHORIZER_KMS_KEY_VERSION", data)
            self.assertNotIn("STOREFRONT_PREVIEW_ORIGINS", data)

    def test_retired_preview_origins_fail_before_mutation(self):
        for value in ["", "[]", '["https://reviewed-preview.vercel.app"]', "malformed"]:
            with self.subTest(value=value), patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=self.secret_env() | {"STOREFRONT_PREVIEW_ORIGINS": value}), patch.object(operations, "apply") as apply, patch.object(operations, "run") as execute:
                with self.assertRaisesRegex(ValueError, "Unsupported backend env keys: STOREFRONT_PREVIEW_ORIGINS"):
                    operations.secret(self.a)
                apply.assert_not_called()
                execute.assert_not_called()

    def test_retired_media_settings_fail_before_mutation(self):
        for key in ["MEDIA_DELIVERY_PROVIDER", "MEDIA_GATEWAYS", "MEDIA_DELIVERY_ORIGIN", "MEDIA_DELIVERY_KEY_ID", "MEDIA_DELIVERY_SIGNING_KEY"]:
            with self.subTest(key=key), patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=self.secret_env() | {key: ""}), patch.object(operations, "apply") as apply:
                with self.assertRaises(ValueError): operations.secret(self.a)
                apply.assert_not_called()

    def test_bad_credentials_or_unknown_env_keys_fail_before_mutation(self):
        variants = [self.secret_env() | {"DATABASE_URL": "forbidden"}, self.secret_env() | {"KUPO_URL": ""}, self.secret_env() | {"DB_API_PASSWORD": "short"}, self.secret_env() | {"DB_API_PASSWORD": self.secret_env()["DB_INDEXER_PASSWORD"]}]
        for env in variants:
            with self.subTest(keys=set(env)), patch.object(operations, "verify_context"), patch.object(operations, "read_env", return_value=env), patch.object(operations, "apply") as apply:
                with self.assertRaises(ValueError):
                    operations.secret(self.a)
                apply.assert_not_called()

    def test_ca_distribution_decodes_certificate_and_rejects_junk(self):
        for text, valid in [("-----BEGIN CERTIFICATE-----\nfixture\n-----END CERTIFICATE-----", True), ("not-a-certificate", False)]:
            with self.subTest(valid=valid), patch.object(operations, "value", return_value={"data": {"ca.crt": base64.b64encode(text.encode()).decode()}}), patch.object(operations, "apply") as apply:
                if valid:
                    operations.ca_config(self.a)
                    self.assertEqual({v["metadata"]["namespace"] for v in apply.call_args.args[1]}, {"public", "cardano", "postgres"})
                else:
                    with self.assertRaises(ValueError):
                        operations.ca_config(self.a)
                    apply.assert_not_called()

    def test_release_requires_explicit_version_and_digest_in_selected_repository(self):
        for version in ["", "latest", "v1", "../escape", "v1.2.3;echo", "v1.2.3-RC1"]:
            with self.subTest(version=version), self.assertRaises(ValueError):
                operations.release_file(arguments(version=version))
        with tempfile.TemporaryDirectory() as temp:
            filename = Path(temp) / "release.json"
            record = {key: getattr(self.a, key) for key in ["project", "region", "cluster", "api_host", "storefront_host", "media_bucket", "backup_bucket"]}
            for image in [self.a.registry + "/backend:v0.1.0", "other.example/backend@sha256:" + "a" * 64, self.a.image]:
                filename.write_text(json.dumps(record | {"image": image, "contract_release": '{"network":"mainnet"}'}))
                with self.subTest(image=image), patch.object(operations, "release_file", return_value=filename), patch.object(operations,"verify_contract_release") as verify:
                    if image == self.a.image:
                        operations.image_reference(self.a)
                        self.assertEqual(self.a.contract_release, '{"network":"mainnet"}')
                        verify.assert_called_once_with({'network':'mainnet'})
                    else:
                        with self.assertRaises(ValueError):
                            operations.image_reference(self.a)
            filename.write_text(json.dumps(record | {"image": self.a.image, "cluster": "other"}))
            with patch.object(operations, "release_file", return_value=filename), self.assertRaises(ValueError):
                operations.image_reference(self.a)

    def test_local_build_loads_one_supported_architecture(self):
        for arch in ["linux/amd64", "linux/arm64"]:
            self.preflight_calls.reset_mock()
            with self.subTest(arch=arch), patch.object(operations, "run", return_value=result()) as execute, patch.object(operations,"run_image_build") as build, patch.object(operations,'build_log_dir',return_value=Path('/tmp/fixture-build-logs')):
                self.invoke("image-build", "--platform", arch)
            execute.assert_not_called()
            self.assertEqual([call.args[0][:2] for call in self.preflight_calls.call_args_list],[['docker','info'],['docker','buildx']])
            self.assertTrue(all(call.kwargs['timeout']==30 for call in self.preflight_calls.call_args_list))
            self.assertEqual(build.call_count,3)
            self.assertEqual({call.args[1] for call in build.call_args_list},set(operations.IMAGE_SERVICES))
            argv=build.call_args.args[0]
            self.assertEqual(argv[argv.index("--platform") + 1], arch)
            self.assertIn("--load", argv)
            self.assertNotIn("--push", argv)
            self.assertIn("--progress=plain",argv)
        with patch.object(operations, "run") as execute, self.assertRaises(ValueError):
            self.invoke("image-build", "--platform", "linux/386")
        execute.assert_not_called()

    def test_publish_refuses_existing_version_or_missing_architecture(self):
        with patch.object(operations, "run", return_value=result()) as execute, self.assertRaises(ValueError):
            self.invoke("release")
        self.assertEqual(execute.call_count, 1)
        self.assertEqual(execute.call_args.args[0][0],'gcloud')
        self.assertEqual(self.preflight_calls.call_count,2)
        with patch.object(operations, "run") as execute, self.assertRaises(ValueError):
            self.invoke("release", "--platforms", "linux/amd64")
        execute.assert_not_called()

    def test_build_timeout_is_validated_before_docker_or_registry_access(self):
        for timeout in ['0','-1','86401']:
            with self.subTest(timeout=timeout),patch.object(operations,'run') as execute,self.assertRaises(ValueError):
                self.invoke('release','--build-timeout-seconds',timeout)
            execute.assert_not_called()

    def test_docker_preflight_failure_prevents_registry_access_and_logs(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            for failure_at in [0,1]:
                calls=[]
                def preflight(argv,**kwargs):
                    calls.append(argv)
                    if len(calls)==failure_at+1: raise RuntimeError('daemon unavailable')
                    return result()
                with self.subTest(failure_at=failure_at),patch.object(operations,'ROOT',root),patch.object(operations,'run') as execute,patch.object(operations,'run_docker_preflight_command',side_effect=preflight),patch.object(operations,'run_image_build') as build,self.assertRaisesRegex(RuntimeError,'Docker build preflight failed'):
                    self.invoke('release')
                self.assertTrue(all(argv[0]=='docker' for argv in calls))
                self.assertEqual(len(calls),failure_at+1)
                execute.assert_not_called()
                build.assert_not_called()
                self.assertFalse((root/'deploy/build-logs').exists())
                self.assertFalse((root/'deploy/releases/v0.1.0.json').exists())

    def test_registry_missing_diagnostic_is_explicit_and_fail_closed(self):
        for message in ['NOT_FOUND: image', 'ERROR: (gcloud.artifacts.docker.images.describe) Image not found.\n']:
            self.assertTrue(operations.registry_image_missing(result(returncode=1,stderr=message)))
        for message in ['PERMISSION_DENIED: no access', 'connection timed out', 'PERMISSION_DENIED: registry failed after NOT_FOUND', 'NOT_FOUND: image\nPERMISSION_DENIED: no access', 'NOT_FOUND: image\nconnection timed out', 'NOT_FOUND: image\nERROR: quota exceeded', 'Image not found.',
                        'ERROR: (other.command) Image not found.', 'ERROR: (gcloud.artifacts.docker.images.describe) permission denied']:
            self.assertFalse(operations.registry_image_missing(result(returncode=1,stderr=message)))
        self.assertFalse(operations.registry_image_missing(result(returncode=0,stderr='NOT_FOUND')))
        help_text = ('ERROR: (gcloud.artifacts.docker.images.describe) Image not found.\n\n'
                     'A valid container image can be referenced by tag or digest, has the format of\n'
                     '  LOCATION-docker.pkg.dev/PROJECT-ID/REPOSITORY-ID/IMAGE:tag\n'
                     '  LOCATION-docker.pkg.dev/PROJECT-ID/REPOSITORY-ID/IMAGE@sha256:digest\n')
        self.assertTrue(operations.registry_image_missing(result(returncode=1,stderr=help_text)))
        self.assertFalse(operations.registry_image_missing(result(returncode=1,stderr=help_text+'ERROR: quota exceeded\n')))


    def test_registry_probe_requires_confirmed_not_found_before_auth(self):
        for stderr in ['PERMISSION_DENIED: no access','connection timed out']:
            with self.subTest(stderr=stderr),tempfile.TemporaryDirectory() as temp:
                root=Path(temp)
                def execute(argv,**kwargs):
                    if 'describe' in argv: return result(returncode=1,stderr=stderr)
                    return result()
                with patch.object(operations,'ROOT',root),patch.object(operations,'run',side_effect=execute) as calls,patch.object(operations,'run_image_build') as build,self.assertRaisesRegex(RuntimeError,'Unable to verify whether image tag exists'):
                    self.invoke('release')
                self.assertEqual(len(calls.call_args_list),1)
                self.assertNotIn('auth',str(calls.call_args_list))
                build.assert_not_called()
                self.assertFalse((root/'deploy/releases/v0.1.0.json').exists())

    def test_publish_records_multiarch_digest_without_secret_values(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "backend/migrations").mkdir(parents=True)
            (root / "backend/migrations/001_init.sql").write_text("SELECT 1;")
            def execute(argv, **kwargs):
                return result(returncode=1 if "describe" in argv else 0,stderr='NOT_FOUND: image' if 'describe' in argv else '')
            with patch.object(operations, "ROOT", root), patch.object(operations, "run", side_effect=execute) as calls, patch.object(operations,"run_image_build") as builds, patch.object(operations, "value", return_value={"image_summary": {"digest": "sha256:" + "b" * 64}}) as readback:
                self.invoke("release")
            self.assertEqual([call.args[0][:2] for call in self.preflight_calls.call_args_list],[['docker','info'],['docker','buildx']])
            self.assertEqual(builds.call_count,3)
            self.assertEqual({call.args[1] for call in builds.call_args_list},set(operations.IMAGE_SERVICES))
            for call in builds.call_args_list:
                build=call.args[0]
                self.assertEqual(build[build.index("--platform") + 1], "linux/amd64,linux/arm64")
                self.assertIn("--push", build)
                self.assertNotIn("--load", build)
                self.assertIn("--progress=plain",build)
                self.assertEqual(call.args[3],1800)
                self.assertTrue(call.kwargs['pushed'])
                self.assertEqual(call.args[2].parent.parent,root/'deploy/build-logs')
            record = json.loads((root / "deploy/releases/v0.1.0.json").read_text())
            self.assertEqual(record["images"],{service:self.a.registry+'/'+service+'@sha256:'+'b'*64 for service in operations.IMAGE_SERVICES})
            self.assertEqual(len([call for call in calls.call_args_list if call.args[0][0]=='docker']),0)
            self.assertTrue(all(call.kwargs.get('timeout')==60 for call in calls.call_args_list))
            self.assertEqual(readback.call_count,3)
            self.assertTrue(all(call.kwargs.get('timeout')==60 for call in readback.call_args_list))
            self.assertIn("001_init.sql", record["migrations"])
            self.assertNotIn("DATABASE_URL", json.dumps(record))

    def test_failed_or_timed_out_publish_keeps_log_without_release_record(self):
        for failure in ['EOF','timed out']:
            with self.subTest(failure=failure),tempfile.TemporaryDirectory() as temp:
                root=Path(temp)
                (root/'backend/migrations').mkdir(parents=True)
                (root/'backend/migrations/001_init.sql').write_text('SELECT 1;')
                def execute(argv,**kwargs): return result(returncode=1 if 'describe' in argv else 0,stderr='NOT_FOUND: image' if 'describe' in argv else '')
                def fail_build(argv,service,path,timeout,**kwargs):
                    path.write_text(failure+'\n')
                    raise RuntimeError(failure)
                with patch.object(operations,'ROOT',root),patch.object(operations,'run',side_effect=execute),patch.object(operations,'run_image_build',side_effect=fail_build),patch.object(operations,'value') as readback,self.assertRaisesRegex(RuntimeError,failure):
                    self.invoke('release')
                self.assertEqual(len(list((root/'deploy/build-logs').glob('*/public-api.log'))),1)
                self.assertFalse((root/'deploy/releases/v0.1.0.json').exists())
                readback.assert_not_called()

    def test_service_release_requires_all_images_in_their_exact_repositories(self):
        record={key:getattr(self.a,key) for key in ['project','region','cluster','api_host','storefront_host','media_bucket','backup_bucket']}
        images={service:self.a.registry+'/'+service+'@sha256:'+'b'*64 for service in operations.IMAGE_SERVICES}
        variants=[images,dict(list(images.items())[:2]),images|{'unknown':self.a.image},images|{'public-api':images['cardano-chain-indexer']},images|{'public-api':self.a.registry+'/public-api:v0.1.0'},images|{'public-api':None}]
        with tempfile.TemporaryDirectory() as temp:
            path=Path(temp)/'release.json'
            for variant in variants:
                path.write_text(json.dumps(record|{'images':variant}))
                with self.subTest(images=variant),patch.object(operations,'release_file',return_value=path):
                    if variant==images:
                        operations.image_reference(self.a)
                        self.assertEqual(self.a.images,images)
                        self.assertEqual(self.a.image,images['public-api'])
                    else:
                        with self.assertRaises(ValueError):operations.image_reference(self.a)

    def test_publish_detects_changed_concurrent_sql_and_does_not_record_release(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            sql = root / "backend/migrations/concurrent/offers.sql"
            sql.parent.mkdir(parents=True)
            sql.write_text("CREATE INDEX CONCURRENTLY old;")
            def execute(argv, **kwargs):
                return result(returncode=1 if "describe" in argv else 0,stderr='NOT_FOUND: image' if 'describe' in argv else '')
            def build(argv,service,path,timeout,**kwargs):
                sql.write_text("CREATE INDEX CONCURRENTLY changed;")
            with patch.object(operations, "ROOT", root), patch.object(operations, "run", side_effect=execute),patch.object(operations,'run_image_build',side_effect=build), patch.object(operations, "value", return_value={"image_summary": {"digest": "sha256:" + "b" * 64}}), self.assertRaises(ValueError):
                self.invoke("release")
            self.assertFalse((root / "deploy/releases/v0.1.0.json").exists())

    def test_publish_checks_embedded_sql_separately_from_transactional_history(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            sql = root / "backend/migrations/concurrent/offers.sql"
            sql.parent.mkdir(parents=True)
            sql.write_text("CREATE INDEX CONCURRENTLY fixture;")
            (sql.parent.parent / "001_init.sql").write_text("SELECT 1;")
            with patch.object(operations, "ROOT", root):
                self.assertEqual(set(operations.schema_checksums()), {"001_init.sql"})
                self.assertEqual(set(operations.embedded_checksums()), {"001_init.sql", "concurrent/offers.sql"})

    def test_publish_rejects_invalid_digest_without_recording_release(self):
        def execute(argv,**kwargs): return result(returncode=1 if 'describe' in argv else 0,stderr='NOT_FOUND: image' if 'describe' in argv else '')
        with tempfile.TemporaryDirectory() as temp, patch.object(operations, "ROOT", Path(temp)), patch.object(operations, "run", side_effect=execute),patch.object(operations,'run_image_build'), patch.object(operations, "value", return_value={"image_summary": {"digest": "latest"}}), self.assertRaises(ValueError):
            (Path(temp)/'backend').mkdir()
            self.invoke("release")
        self.assertFalse((Path(temp) / "deploy/releases/v0.1.0.json").exists())

    def test_all_service_builds_use_one_snapshot_and_source_changes_block_record(self):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            (root/'backend/migrations').mkdir(parents=True)
            (root/'backend/migrations/001_init.sql').write_text('SELECT 1;')
            source=root/'backend/main.go';source.write_text('version-A')
            (root/'backend/.env.private').write_text('private credential')
            (root/'backend/operator.key').write_text('private key')
            contexts=[];versions=[]
            def execute(argv,**kwargs): return result(returncode=1 if 'describe' in argv else 0,stderr='NOT_FOUND: image' if 'describe' in argv else '')
            def build(argv,service,path,timeout,**kwargs):
                context=Path(argv[-1]);contexts.append(context)
                versions.append((context/'backend/main.go').read_text())
                self.assertFalse((context/'backend/.env.private').exists())
                self.assertFalse((context/'backend/operator.key').exists())
                source.write_text('version-B')
            with patch.object(operations,'ROOT',root),patch.object(operations,'run',side_effect=execute),patch.object(operations,'run_image_build',side_effect=build),patch.object(operations,'value',return_value={'image_summary':{'digest':'sha256:'+'b'*64}}),self.assertRaisesRegex(ValueError,'Backend sources changed'):
                self.invoke('release')
            self.assertEqual(versions,['version-A']*3)
            self.assertEqual(len(set(contexts)),1)
            self.assertFalse(contexts[0].exists())
            self.assertFalse((root/'deploy/releases/v0.1.0.json').exists())

    def test_schema_compatibility_requires_exact_ids_and_checksums(self):
        for installed, accepted in [("001_init\tchecksum\n", True), ("001_init\tchanged\n", False), ("001_init\tchecksum\n002_breaking\tnew\n", False), ("", False)]:
            with self.subTest(installed=installed), patch.object(operations, "value", return_value={"items": [{"metadata": {"name": "aggro-pg-1"}}]}), patch.object(operations, "run", return_value=result(installed)):
                if accepted:
                    operations.schema_compatible(self.a, {"migrations": {"001_init.sql": "checksum"}})
                else:
                    with self.assertRaises(ValueError):
                        operations.schema_compatible(self.a, {"migrations": {"001_init.sql": "checksum"}})

    def test_history_schema_rejects_pre_history_release_records(self):
        current = operations.schema_checksums()
        self.assertIn('005_ogmios_history.sql', current)
        installed = ''.join(f"{name.removesuffix('.sql')}\t{checksum}\n" for name, checksum in sorted(current.items()))
        old = {name: checksum for name, checksum in current.items() if name != '005_ogmios_history.sql'}
        with patch.object(operations, 'value', return_value={'items': [{'metadata': {'name': 'aggro-pg-1'}}]}), patch.object(operations, 'run', return_value=result(installed)):
            operations.schema_compatible(self.a, {'migrations': current})
            with self.assertRaisesRegex(ValueError, 'Installed schema differs'):
                operations.schema_compatible(self.a, {'migrations': old})

    def test_restore_proof_must_match_current_database_uid(self):
        for source, accepted in [("current", True), ("other", False), (None, False)]:
            with self.subTest(source=source), patch.object(operations, "value", side_effect=[{"data": {"sourceUID": source,"schemaSHA256":operations.schema_fingerprint({'001_init':'checksum'})}}, {"metadata": {"uid": "current"}}]), patch.object(operations,'migration_checksums',return_value={'001_init':'checksum'}):
                if accepted:
                    operations.require_restore(self.a)
                else:
                    with self.assertRaises(ValueError):
                        operations.require_restore(self.a)

    def test_same_database_restore_requires_current_schema_fingerprint(self):
        original={'001_init':'old'}
        changed={'001_init':'changed'}
        for recorded, current, accepted in [(operations.schema_fingerprint(original),original,True),(None,original,False),('malformed',original,False),(operations.schema_fingerprint(original),changed,False),(operations.schema_fingerprint(original),{**original,'005_ogmios_history':'new'},False)]:
            with self.subTest(recorded=recorded,current=current), patch.object(operations,'value',side_effect=[{'data':{'sourceUID':'current','schemaSHA256':recorded}},{'metadata':{'uid':'current'}}]), patch.object(operations,'migration_checksums',return_value=current):
                if accepted: operations.require_restore(self.a)
                else:
                    with self.assertRaisesRegex(ValueError,'current migration schema'): operations.require_restore(self.a)

    def test_restored_schema_requires_exact_ids_and_checksums(self):
        current={'001_init':'first','005_ogmios_history':'second'}
        for restored,accepted in [(current,True),({'001_init':'first','004_other':'second'},False),({'001_init':'changed','005_ogmios_history':'second'},False),({'001_init':'first'},False)]:
            with self.subTest(restored=restored), patch.object(operations,'migration_checksums',side_effect=[restored,current]) as checks:
                if accepted: self.assertEqual(operations.restored_schema_fingerprint(self.a,'recovery'),operations.schema_fingerprint(current))
                else:
                    with self.assertRaisesRegex(ValueError,'Restored migration schema differs'): operations.restored_schema_fingerprint(self.a,'recovery')
                self.assertEqual([call.args for call in checks.call_args_list],[(self.a,'recovery'),(self.a,)])

    def test_restore_schema_mismatch_never_publishes_verified_marker(self):
        with patch.object(operations,'verify_context'), patch.object(operations,'backup_check',return_value='completed-backup'), patch.object(operations,'run',side_effect=lambda argv,**kw: result(json.dumps({'metadata':{'uid':'created-uid'}}) if 'create' in argv else '16|5|10|4')), patch.object(operations,'value',return_value={'items':[{'metadata':{'name':'recovery-1'}}]}), patch.object(operations,'cleanup_restore'), patch.object(operations,'restored_schema_fingerprint',side_effect=ValueError('Restored migration schema differs')), patch.object(operations,'apply') as apply, self.assertRaisesRegex(ValueError,'Restored migration schema differs'):
            operations.restore_check(self.a)
        self.assertFalse(any(obj['kind']=='ConfigMap' for call in apply.call_args_list for obj in call.args[1]))

    def test_restore_cli_default_and_boundary_budgets(self):
        for timeout in [None,1,86400]:
            args=[] if timeout is None else ['--restore-timeout-seconds',str(timeout)]
            with self.subTest(timeout=timeout),patch.object(operations,'restore_check') as restore:
                self.invoke('restore-check',*args)
            parsed=restore.call_args.args[0]
            self.assertEqual(parsed.restore_timeout_seconds,3600 if timeout is None else timeout)
            self.assertEqual(parsed.backup_timeout_seconds,7200)

    def test_restore_cli_rejects_invalid_budget_before_any_subprocess_or_mutation(self):
        for command in ['restore-check','deploy']:
            for timeout in ['0','-1','86401','true','1.5','']:
                with self.subTest(command=command,timeout=timeout),patch.object(operations,'run') as run,patch.object(operations,'apply') as apply,patch.object(operations,'backup_check') as backup,patch.object(operations,'verify_context') as verify,patch.object(operations,'restore_check') as restore,contextlib.redirect_stderr(io.StringIO()):
                    with self.assertRaises((ValueError,SystemExit)):
                        self.invoke(command,'--restore-timeout-seconds',timeout)
                for operation in [run,apply,backup,verify,restore]: operation.assert_not_called()

    def test_backup_timeout_is_validated_before_cluster_or_resource_access(self):
        for timeout in [0,-1,86401,True,'7200']:
            with self.subTest(timeout=timeout), patch.object(operations,'verify_context') as verify, patch.object(operations,'apply') as apply:
                self.a.backup_timeout_seconds=timeout
                with self.assertRaisesRegex(ValueError,'BACKUP_TIMEOUT_SECONDS'):
                    operations.backup_check(self.a)
                verify.assert_not_called()
                apply.assert_not_called()
        self.a.backup_timeout_seconds=17
        with patch.object(operations,'verify_context'),patch.object(operations,'apply'),patch.object(operations.time,'monotonic',side_effect=[0,18]),self.assertRaisesRegex(ValueError,'17s operator deadline; inspect this Backup'):
            operations.backup_check(self.a)
        del self.a.backup_timeout_seconds

    def test_backup_phase_completion_failure_and_timeout(self):
        for phases, accepted in [(["running", "completed"], True), (["failed"], False)]:
            with self.subTest(phases=phases), patch.object(operations, "verify_context"), patch.object(operations, "apply"), patch.object(operations, "value", side_effect=[{"status": {"phase": p}} for p in phases]), patch.object(operations.time, "sleep"), contextlib.redirect_stdout(io.StringIO()):
                if accepted:
                    self.assertTrue(operations.backup_check(self.a).startswith("operator-backup-"))
                else:
                    with self.assertRaises(ValueError):
                        operations.backup_check(self.a)
        with patch.object(operations, "verify_context"), patch.object(operations, "apply"), patch.object(operations.time, "monotonic", side_effect=[0, 7201]), self.assertRaises(ValueError):
            operations.backup_check(self.a)

    def test_restore_binds_recovery_identity_before_creating_cluster_and_records_uid(self):
        events = []
        def execute(argv, **kwargs):
            events.append(("run", argv, kwargs))
            return result(json.dumps({"metadata":{"uid":"created-uid"}}) if "create" in argv else "16|1|10|4" if "psql" in argv else "")
        def apply(a, values, **kwargs):
            events.append(("apply", values))
        with patch.object(operations, "verify_context"), patch.object(operations, "backup_check", return_value="completed-backup"), patch.object(operations,'restored_schema_fingerprint',return_value='schema-proof'), patch.object(operations.time, "time", return_value=123), patch.object(operations.uuid, "uuid4", return_value=SimpleNamespace(hex="a"*32)), patch.object(operations,"cleanup_restore") as cleanup, patch.object(operations, "run", side_effect=execute), patch.object(operations, "apply", side_effect=apply), patch.object(operations, "value", side_effect=[{"items": [{"metadata": {"name": "recovery-1"}}]}, {"metadata": {"uid": "primary-uid"}}]), contextlib.redirect_stdout(io.StringIO()):
            operations.restore_check(self.a)
        binding = events[0][1]
        self.assertIn("aggro-pg-restore@ben-gcloud.iam.gserviceaccount.com", binding)
        self.assertIn("serviceAccount:ben-gcloud.svc.id.goog[postgres/aggro-restore-123-aaaaaaaa]", binding)
        cluster = json.loads(events[1][2]["data"])
        self.assertEqual(cluster["metadata"]["name"], "aggro-restore-123-aaaaaaaa")
        self.assertEqual(cluster["metadata"]["labels"], {"aggro.pro/restore-run":"a"*32})
        self.assertIn("create",events[1][1])
        cleanup.assert_called_once_with(self.a,"aggro-restore-123-aaaaaaaa","a"*32,"created-uid")
        proof = events[-1][1][0]
        self.assertEqual(proof["data"]["sourceUID"], "primary-uid")
        self.assertEqual(proof["data"]["backup"], "completed-backup")
        self.assertEqual(proof['data']['schemaSHA256'],'schema-proof')

    def test_failed_restore_does_not_issue_verified_marker(self):
        for response in ["15|1|10|4", "16|0|10|4", "malformed"]:
            with self.subTest(response=response), patch.object(operations, "verify_context"), patch.object(operations, "backup_check", return_value="completed-backup"), patch.object(operations, "run", side_effect=lambda argv,**kw: result(json.dumps({"metadata":{"uid":"created-uid"}}) if "create" in argv else response)), patch.object(operations,"cleanup_restore") as cleanup, patch.object(operations, "apply") as apply, patch.object(operations, "value", return_value={"items": [{"metadata": {"name": "recovery-1"}}]}), self.assertRaises(ValueError):
                operations.restore_check(self.a)
            cleanup.assert_called_once()
            self.assertFalse(any(value["kind"] == "ConfigMap" for call in apply.call_args_list for value in call.args[1]))

    def test_migrate_waits_for_completion_and_dns_compatible_job_name(self):
        with patch.object(operations, "metadata_cutover_fence") as fence, patch.object(operations, "ca_config"), patch.object(operations.time, "time", return_value=123), patch.object(operations, "apply") as apply, patch.object(operations, "wait_job") as wait, patch.object(operations, "value", return_value={"items": [{"metadata": {"name": "aggro-pg-1"}}]}), patch.object(operations, "run", return_value=result("3")), contextlib.redirect_stdout(io.StringIO()):
            operations.migrate(arguments(version="v0.1.0-rc1"))
        fence.assert_called_once()
        name = apply.call_args.args[1][0]["metadata"]["name"]
        self.assertRegex(name, r"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")
        self.assertEqual(wait.call_args.args[1], name)

    def test_metadata_cutover_stops_writers_before_target_freeze(self):
        for installed, present, expected in [({},False,False),({'005_ogmios_history':'old'},True,True),({'006_history_metadata':'new'},True,False)]:
            deployments={'items':[{'metadata':{'name':'chain-indexer'}}] if present else []}
            with self.subTest(installed=installed,present=present), patch.object(operations,'value',side_effect=[deployments,{'items':[{'metadata':{'name':'terminating'}}]},{'items':[]}]) as read, patch.object(operations,'migration_checksums',return_value=installed), patch.object(operations,'run',return_value=result()) as execute, patch.object(operations.time,'sleep'), contextlib.redirect_stdout(io.StringIO()):
                operations.metadata_cutover_fence(self.a)
                self.assertEqual(execute.call_count,1 if expected else 0)
                if expected:
                    self.assertIn('--replicas=0',execute.call_args.args[0])
                    self.assertEqual(read.call_count,3)

    def test_metadata_cutover_selects_actual_unlabelled_deployment(self):
        deployment=next(d for d in operations.resources.applications(self.a) if d['metadata']['name']=='chain-indexer')
        self.assertNotIn('labels',deployment['metadata'])
        with patch.object(operations,'value',side_effect=[{'items':[deployment]},{'items':[]}]) as read, patch.object(operations,'migration_checksums',return_value={'005_ogmios_history':'old'}), patch.object(operations,'run',return_value=result()) as execute, contextlib.redirect_stdout(io.StringIO()):
            operations.metadata_cutover_fence(self.a)
        self.assertNotIn('-l',read.call_args_list[0].args[0])
        self.assertIn('deployment/chain-indexer',execute.call_args.args[0])

    def test_metadata_cutover_timeout_fails_closed(self):
        with patch.object(operations,'value',return_value={'items':[{'metadata':{'name':'chain-indexer'}}]}), patch.object(operations,'migration_checksums',return_value={'005_ogmios_history':'old'}), patch.object(operations,'run',return_value=result()), patch.object(operations.time,'monotonic',side_effect=[0,181]):
            with self.assertRaisesRegex(ValueError,'writers did not stop'):
                operations.metadata_cutover_fence(self.a)

    def test_migrate_role_readiness_timeout_never_starts_sql_job(self):
        with patch.object(operations, "ca_config"), patch.object(operations.time, "monotonic", side_effect=[0, 181]), patch.object(operations, "apply") as apply, self.assertRaises(ValueError):
            operations.migrate(self.a)
        apply.assert_not_called()

    def deploy_mocks(self, events, reject=None, missing_proof=False):
        stack = contextlib.ExitStack()
        self.addCleanup(stack.close)
        def event(name):
            def call(*args, **kwargs):
                events.append(name)
                if reject == name:
                    raise ValueError("rejected " + name)
            return call
        def image(a):
            a.image = self.a.image
            a.contract_release = '{"network":"mainnet","release":"v0.1.0"}'
            return {"migrations": {"001_init.sql": "checksum"}}
        def apply(a, objects, **kwargs):
            events.append(("apply", objects))
        stack.enter_context(patch.object(operations, "verify_context", side_effect=event("context")))
        stack.enter_context(patch.object(operations, "image_reference", side_effect=image))
        for name in ["secret", "migrate", "schema_compatible", "require_restore", "restore_check", "ca_config", "wait_public_api"]:
            stack.enter_context(patch.object(operations, name, side_effect=event(name)))
        stack.enter_context(patch.object(operations, "apply", side_effect=apply))
        stack.enter_context(patch.object(operations, "run", return_value=result(returncode=1 if missing_proof else 0)))

    def test_first_full_deploy_migrates_then_restores_before_starting_workers(self):
        events = []
        self.deploy_mocks(events, missing_proof=True)
        self.invoke("deploy")
        worker_index = next(i for i, value in enumerate(events) if isinstance(value, tuple) and any(obj["kind"] == "Deployment" for obj in value[1]))
        self.assertLess(events.index("migrate"), events.index("restore_check"))
        self.assertLess(events.index("restore_check"), events.index("require_restore"))
        self.assertLess(events.index("require_restore"), worker_index)

    def test_scoped_release_config_and_workloads_only_touch_requested_namespace(self):
        for command, namespace in [("deploy-api", "public"), ("deploy-indexers", "cardano")]:
            with self.subTest(command=command):
                events = []
                self.deploy_mocks(events)
                self.invoke(command)
                applied = [obj for event in events if isinstance(event, tuple) for obj in event[1]]
                self.assertEqual({obj["metadata"]["namespace"] for obj in applied}, {namespace})
                self.assertNotIn("migrate", events)
                self.assertNotIn("secret", events)
                self.assertTrue(any(obj["kind"] == "ConfigMap" and obj["metadata"]["name"] == "contract-release" for obj in applied))

    def test_rejected_release_never_mutates_cluster_config_or_workloads(self):
        for command in ['rollback','deploy-indexers']:
            for gate in ["schema_compatible", "require_restore"]:
                with self.subTest(gate=gate):
                    events = []
                    self.deploy_mocks(events, reject=gate)
                    with self.assertRaises(ValueError):
                        self.invoke(command)
                    self.assertFalse(any(isinstance(event, tuple) for event in events), "release mutated Kubernetes before compatibility/restore gates")
                    self.assertNotIn("ca_config", events)
                    self.assertNotIn("migrate", events)
                    self.assertNotIn("secret", events)

    def holder_deploy_mocks(self, events, reject_rollout=False, missing=None):
        self.deploy_mocks(events)
        def image(a):
            a.image = self.a.image
            a.contract_release = json.dumps({'network': 'mainnet', 'serviceFeeVersion': 'holder-v1'})
            return {'migrations': {'001_init.sql': 'checksum'}}
        def execute(argv, **kwargs):
            events.append(('run', argv, kwargs))
            if missing and 'get' in argv and missing in argv:
                raise RuntimeError('missing prerequisite')
            if reject_rollout and 'deployment/fee-authorizer' in argv and 'rollout' in argv:
                raise RuntimeError('authorizer not ready')
            return result()
        for name, side_effect in [('image_reference', image), ('run', execute),
                                  ('ca_config', lambda a, namespaces=('public', 'cardano', 'postgres'): events.append(('ca', set(namespaces))))]:
            mocked = patch.object(operations, name, side_effect=side_effect)
            mocked.start()
            self.addCleanup(mocked.stop)

    def test_holder_api_prepares_dedicated_authorizer_inputs_without_touching_indexers(self):
        events = []
        self.holder_deploy_mocks(events)
        self.invoke('deploy-api')
        applied = [o for e in events if isinstance(e, tuple) and e[0] == 'apply' for o in e[1]]
        identities = {(o['kind'], o['metadata']['namespace'], o['metadata']['name']) for o in applied}
        expected = {('ConfigMap', 'cardano', 'fee-authorizer-config'),
                    ('ConfigMap', 'cardano', 'fee-authorizer-release'),
                    ('ServiceAccount', 'cardano', 'fee-authorizer'),
                    ('NetworkPolicy', 'cardano', 'fee-authorizer-ingress'),
                    ('NetworkPolicy', 'public', 'api-to-fee-authorizer')}
        self.assertTrue(expected <= identities)
        self.assertNotIn(('ConfigMap', 'cardano', 'backend-config'), identities)
        self.assertNotIn(('ConfigMap', 'cardano', 'contract-release'), identities)
        self.assertEqual({o['metadata']['name'] for o in applied if o['kind'] == 'Deployment'}, {'api', 'fee-authorizer'})
        self.assertFalse(any(o['kind'] in {'Secret', 'Cluster', 'ObjectStore', 'Job'} for o in applied))
        self.assertTrue(any(e == ('ca', {'cardano'}) for e in events))
        self.assertNotIn('secret', events)
        self.assertNotIn('migrate', events)
        self.assertNotIn('restore_check', events)
        self.assertIn('require_restore', events)

    def test_holder_authorizer_rollout_precedes_target_api_application_for_every_api_scope(self):
        for command in ['deploy-api', 'deploy', 'rollback']:
            with self.subTest(command=command):
                events = []
                self.holder_deploy_mocks(events)
                self.invoke(command)
                ready = next(i for i, e in enumerate(events) if isinstance(e, tuple) and e[0] == 'run' and 'rollout' in e[1] and 'deployment/fee-authorizer' in e[1])
                # This asserts target-release application ordering. Full deploy's
                # separately mocked credential/migration side effects remain broad.
                api_changes = [i for i, e in enumerate(events) if isinstance(e, tuple) and e[0] == 'apply' and any(o['metadata'].get('namespace') == 'public' and o['kind'] in {'ConfigMap', 'Deployment'} for o in e[1])]
                self.assertTrue(api_changes)
                self.assertLess(ready, min(api_changes))
                authorizer = next(i for i, e in enumerate(events) if isinstance(e, tuple) and e[0] == 'apply' and any(o['kind'] == 'Deployment' and o['metadata']['name'] == 'fee-authorizer' for o in e[1]))
                private_config = next(i for i, e in enumerate(events) if isinstance(e, tuple) and e[0] == 'apply' and any(o['kind'] == 'ConfigMap' and o['metadata']['name'] == 'fee-authorizer-config' for o in e[1]))
                self.assertLess(private_config, authorizer)
                self.assertLess(authorizer, ready)

    def test_failed_holder_authorizer_never_wires_or_reports_ready_api(self):
        events = []
        self.holder_deploy_mocks(events, reject_rollout=True)
        with self.assertRaisesRegex(RuntimeError, 'authorizer not ready'):
            self.invoke('deploy-api')
        self.assertNotIn('wait_public_api', events)
        applied = [o for e in events if isinstance(e, tuple) and e[0] == 'apply' for o in e[1]]
        self.assertFalse(any(o['metadata'].get('namespace') == 'public' and o['kind'] in {'ConfigMap', 'Deployment'} for o in applied))

    def test_missing_holder_inputs_fail_before_any_mutation(self):
        for missing in ['fee-authorizer-tls', 'backend-fee-authorizer', 'fee-authorizer-ca']:
            with self.subTest(missing=missing):
                events = []
                self.holder_deploy_mocks(events, missing=missing)
                with self.assertRaisesRegex(RuntimeError, 'missing prerequisite'):
                    self.invoke('deploy-api')
                self.assertFalse(any(isinstance(e, tuple) and e[0] in {'apply', 'ca'} for e in events))
                self.assertNotIn('wait_public_api', events)

    def test_holder_api_restore_gate_is_read_only_and_precedes_preparation(self):
        events = []
        self.holder_deploy_mocks(events)
        denied = patch.object(operations, 'require_restore', side_effect=ValueError('restore proof mismatch'))
        with denied, self.assertRaisesRegex(ValueError, 'restore proof mismatch'):
            self.invoke('deploy-api')
        self.assertFalse(any(isinstance(e, tuple) and e[0] in {'apply', 'ca'} for e in events))
        self.assertNotIn('restore_check', events)

    def test_holder_indexer_scope_never_prepares_or_waits_for_authorizer(self):
        events = []
        self.holder_deploy_mocks(events, missing='fee-authorizer-tls')
        self.invoke('deploy-indexers')
        applied = [o for e in events if isinstance(e, tuple) and e[0] == 'apply' for o in e[1]]
        self.assertFalse(any(o['metadata']['name'].startswith('fee-authorizer') or o['metadata']['name'] == 'api-to-fee-authorizer' for o in applied))
        self.assertFalse(any(isinstance(e, tuple) and e[0] == 'run' and 'deployment/fee-authorizer' in e[1] for e in events))

    def test_null_api_release_does_not_prepare_or_require_authorizer(self):
        events = []
        self.holder_deploy_mocks(events, missing='fee-authorizer-tls')
        def image(a):
            a.image = self.a.image
            a.contract_release = None
            return {'migrations': {'001_init.sql': 'checksum'}}
        with patch.object(operations, 'image_reference', side_effect=image):
            self.invoke('deploy-api')
        applied = [o for e in events if isinstance(e, tuple) and e[0] == 'apply' for o in e[1]]
        self.assertEqual({o['metadata']['namespace'] for o in applied}, {'public'})
        self.assertNotIn('require_restore', events)
        self.assertFalse(any(isinstance(e, tuple) and e[0] == 'run' and 'fee-authorizer-tls' in e[1] for e in events))

    def test_holder_metadata_preflight_is_bounded_and_never_requests_secret_values(self):
        events = []
        self.holder_deploy_mocks(events)
        self.invoke('deploy-api')
        reads = [e for e in events if isinstance(e, tuple) and e[0] == 'run' and 'get' in e[1] and any(x in e[1] for x in ['fee-authorizer-tls', 'backend-fee-authorizer', 'fee-authorizer-ca'])]
        self.assertEqual(len(reads), 3)
        for _, argv, kwargs in reads:
            self.assertIn('--no-headers', argv)
            self.assertIn('--request-timeout=10s', argv)
            self.assertEqual(kwargs['timeout'], 15)
            self.assertNotIn('json', argv)
            self.assertNotIn('jsonpath', ' '.join(argv))
            self.assertEqual(kwargs['private'], 'secret' in argv)

    def test_holder_private_preparation_failure_leaves_api_configuration_untouched(self):
        for failed in ['apply', 'ca']:
            with self.subTest(failed=failed):
                events = []
                self.holder_deploy_mocks(events)
                def apply(a, objects, **kwargs):
                    if failed == 'apply' and any(o['metadata']['name'] == 'fee-authorizer-config' for o in objects):
                        raise RuntimeError('private preparation failed')
                    events.append(('apply', objects))
                def ca(a, namespaces=('public', 'cardano', 'postgres')):
                    if failed == 'ca' and set(namespaces) == {'cardano'}:
                        raise RuntimeError('private preparation failed')
                    events.append(('ca', set(namespaces)))
                with patch.object(operations, 'apply', side_effect=apply), patch.object(operations, 'ca_config', side_effect=ca), self.assertRaisesRegex(RuntimeError, 'private preparation failed'):
                    self.invoke('deploy-api')
                applied = [o for e in events if isinstance(e, tuple) and e[0] == 'apply' for o in e[1]]
                self.assertFalse(any(o['metadata'].get('namespace') == 'public' and o['kind'] in {'ConfigMap', 'Deployment'} for o in applied))
                self.assertNotIn('wait_public_api', events)

    def test_full_holder_deploy_keeps_explicit_broader_credential_migration_semantics(self):
        events = []
        self.holder_deploy_mocks(events)
        self.invoke('deploy')
        ready = next(i for i, e in enumerate(events) if isinstance(e, tuple) and e[0] == 'run' and 'rollout' in e[1] and 'deployment/fee-authorizer' in e[1])
        # Full deploy is intentionally not the bounded cold-deploy command:
        # secret() may roll existing clients, migrate() also refreshes their CA.
        self.assertLess(events.index('secret'), ready)
        self.assertLess(events.index('migrate'), ready)

    def test_private_network_nat_and_readonly_restore_bucket_iam_precede_install(self):
        def execute(argv, **kwargs):
            return result(returncode=1 if "describe" in argv else 0)
        cluster, rules, _ = WebhookFirewallTests.legacy_fixture()
        with patch.object(operations, "run", side_effect=execute) as calls, patch.object(operations, "value", side_effect=[cluster, rules, {"dnsResourceRecord": {}}, {"address": "34.1.2.3"}]), contextlib.redirect_stdout(io.StringIO()):
            operations.bootstrap(self.a)
        argv = [call.args[0] for call in calls.call_args_list]
        cluster_index = next(i for i, call in enumerate(argv) if "create-auto" in call)
        nat_index = next(i for i, call in enumerate(argv) if "nats" in call and "create" in call)
        self.assertLess(nat_index, cluster_index)
        subnet = next(call for call in argv if "subnets" in call and "create" in call)
        self.assertIn("--enable-private-ip-google-access", subnet)
        self.assertIn("--enable-private-nodes", argv[cluster_index])
        self.assertNotIn("--enable-ip-alias", argv[cluster_index], "unsupported create-auto flag")
        self.assertNotIn("--gateway-api=standard", argv[cluster_index], "enable Gateway through clusters update")
        updates = [call for call in argv if "clusters" in call and "update" in call]
        self.assertTrue(any("--gateway-api=standard" in call for call in updates))
        firewall = next(call for call in argv if "firewall-rules" in call and "create" in call)
        self.assertIn("--allow=tcp:9443", firewall)
        self.assertEqual(firewall[firewall.index("--source-ranges") + 1], "172.16.0.0/28")
        self.assertEqual(firewall[firewall.index("--target-tags") + 1], "gke-aggro-01234567-node")
        bucket = next(call for call in argv if "add-iam-policy-binding" in call and "serviceAccount:aggro-pg-restore@ben-gcloud.iam.gserviceaccount.com" in call)
        self.assertIn("roles/storage.objectViewer", bucket)
        for call in argv:
            self.assertIn("--project", call)
        self.assertTrue(any("--immutable-tags" in call for call in argv))

    def test_infrastructure_plan_never_invokes_cloud_or_reads_secrets(self):
        with patch.object(operations, "read_env") as read, patch.object(operations.sys, "argv", ["operations.py", "infra-plan"]), contextlib.redirect_stdout(io.StringIO()) as output:
            operations.main()
        read.assert_not_called()
        plan = json.loads(output.getvalue())
        self.assertEqual(plan["namespaces"], ["public", "cardano", "postgres"])
        self.assertEqual(plan["operatorPins"], {"cnpg": "1.30.1", "barman": "0.15.1", "certManager": "1.21.2"})


class OperatorResourceInstallTests(unittest.TestCase):
    def setUp(self):
        OperatorTests.setUp(self)
        from test_operator_resources import live_barman_fixture
        self.deployment_read = patch.object(operations, 'existing_barman_deployment', return_value=live_barman_fixture())
        self.read = self.deployment_read.start()
        self.addCleanup(self.deployment_read.stop)

    invoke=OperatorTests.invoke
    def test_profile_validation_precedes_context_reads_and_mutations(self):
        for command in ['deploy-infra', 'deploy-operators']:
            with self.subTest(command=command), patch.object(operations, 'verify_context') as verify, patch.object(operations, 'run') as execute, self.assertRaises(ValueError):
                self.invoke(command, '--operator-resource-profile', '/missing/profile.json')
            verify.assert_not_called()
            execute.assert_not_called()

    def test_pinned_manifest_shape_is_validated_before_any_mutation(self):
        import replay
        for manifest in [{'kind': 'List', 'items': []}, {'unexpected': 'shape'}]:
            with self.subTest(manifest=manifest), patch.object(operations, 'verify_context'), patch.object(replay, 'guard'), patch.object(operations, 'client_operator_manifest', return_value=manifest), patch.object(operations, 'run') as execute, self.assertRaises(ValueError):
                self.invoke('deploy-operators')
            execute.assert_not_called()

    def test_operator_only_rollout_persists_all_components_without_database_or_cnpg(self):
        import replay
        import operator_resources
        from test_operator_resources import barman_fixture
        profile=operator_resources.load_profile()
        with patch.object(operations, 'verify_context') as verify, patch.object(replay, 'guard') as guard, patch.object(operations, 'client_operator_manifest', return_value=barman_fixture()) as read, patch.object(operations, 'run', return_value=result()) as execute, patch.object(operations, 'secret') as secret, patch.object(operations, 'apply') as apply:
            self.invoke('deploy-operators')
        verify.assert_called_once()
        guard.assert_called_once()
        secret.assert_not_called()
        apply.assert_not_called()
        self.assertEqual(read.call_args.args[0].context,self.a.context)
        self.assertEqual(execute.call_count, 3)
        helm, applied, rollout=execute.call_args_list
        self.assertEqual(helm.args[0][:4], ['helm', 'upgrade', '--install', 'cert-manager'])
        self.assertIn('--reset-values', helm.args[0])
        self.assertEqual(helm.args[0][helm.args[0].index('--values')+1], '-')
        self.assertEqual(json.loads(helm.kwargs['data']), operator_resources.helm_values(profile))
        self.assertEqual(applied.args[0][-4:], ['apply', '--server-side', '-f', '-'])
        container=json.loads(applied.kwargs['data'])['items'][1]['spec']['template']['spec']['containers'][0]
        self.assertEqual(container['resources'], profile['resources']['barmanCloud'])
        self.assertIn('deployment/barman-cloud', rollout.args[0])
        self.assertNotIn('patch', str(execute.call_args_list))
        self.assertNotIn('cnpg-controller-manager', str(execute.call_args_list))
        self.assertEqual(self.read.call_args.args[0].context,self.a.context)

    def test_full_infrastructure_keeps_dependency_order_and_reuses_resource_installer(self):
        import replay
        from test_operator_resources import barman_fixture
        with patch.object(operations, 'verify_context'), patch.object(replay, 'guard'), patch.object(operations, 'client_operator_manifest', return_value=barman_fixture()), patch.object(operations, 'run', return_value=result()) as execute, patch.object(operations, 'secret') as secret, patch.object(operations, 'apply') as apply, patch.object(operations, 'ca_config') as ca:
            self.invoke('deploy-infra')
        calls=[call.args[0] for call in execute.call_args_list]
        self.assertEqual(calls[0][0], 'helm')
        self.assertTrue(calls[1][-1].endswith('/cnpg-1.30.1.yaml'))
        self.assertIn('deployment/cnpg-controller-manager', calls[2])
        self.assertEqual(calls[3][-4:], ['apply', '--server-side', '-f', '-'])
        self.assertIn('deployment/barman-cloud', calls[4])
        secret.assert_called_once()
        apply.assert_called_once()
        ca.assert_called_once()

    def test_explicit_reviewed_profile_is_used_and_baseline_can_replace_it(self):
        import replay
        import operator_resources
        from test_operator_resources import barman_fixture, live_barman_fixture
        baseline=operator_resources.load_profile(operator_resources.BASELINE_PATH)
        production=operator_resources.load_profile()
        reviewed=copy.deepcopy(baseline)
        reviewed['name']='reviewed-profile'
        for i,component in enumerate(operator_resources.COMPONENTS,1):
            reviewed['resources'][component]['requests']['cpu']=str(i*100)+'m'
            reviewed['resources'][component]['limits']['cpu']='1'
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/'reviewed profile.json'
            path.write_text(json.dumps(reviewed))
            for args,expected in [(['--operator-resource-profile',str(path)],reviewed),
                                  (['--operator-resource-profile',str(operator_resources.BASELINE_PATH)],baseline),
                                  ([],production)]:
                self.read.return_value=live_barman_fixture(expected)
                with self.subTest(profile=expected['name']), patch.object(operations,'verify_context'), patch.object(replay,'guard'), patch.object(operations,'client_operator_manifest',return_value=barman_fixture()), patch.object(operations,'run',return_value=result()) as execute:
                    self.invoke('deploy-operators',*args)
                helm,applied,_=execute.call_args_list
                self.assertIn('--reset-values',helm.args[0])
                self.assertEqual(json.loads(helm.kwargs['data']),operator_resources.helm_values(expected))
                resources=json.loads(applied.kwargs['data'])['items'][1]['spec']['template']['spec']['containers'][0]['resources']
                self.assertEqual(resources,expected['resources']['barmanCloud'])

    def test_barman_omitted_limits_are_removed_by_bounded_guarded_resource_only_patch(self):
        import operator_resources
        from test_operator_resources import barman_fixture
        deployment=self.read.return_value
        # This retained foreign cap is below the incoming baseline requests.
        # Applying the incoming requests before removing it would be invalid.
        resources=deployment['spec']['template']['spec']['containers'][0]['resources']
        resources['requests'].update(cpu='100m',memory='128Mi')
        resources['limits'].update(cpu='100m',memory='128Mi')
        admitted=copy.deepcopy(resources)
        def execute_with_resource_validation(argv, **kwargs):
            if 'patch' in argv:
                resource_patch=json.loads(argv[-1])
                admitted.clear()
                admitted.update(copy.deepcopy(resource_patch[-1]['value']))
            elif 'apply' in argv:
                desired=json.loads(kwargs['data'])['items'][1]['spec']['template']['spec']['containers'][0]['resources']
                # Model foreign-owned request fields and retained limit entries:
                # SSA cannot change the former and omission keeps the latter.
                if admitted['requests'] != desired['requests']:
                    raise RuntimeError('SSA resource ownership conflict')
                limits=admitted.get('limits',{}) | desired.get('limits',{})
                for resource,limit in limits.items():
                    if operator_resources.quantity(limit,resource) < operator_resources.quantity(desired['requests'][resource],resource):
                        raise RuntimeError('Request exceeds retained limit')
                admitted.update(requests=copy.deepcopy(desired['requests']),limits=limits)
            return result()
        with patch.object(operations,'client_operator_manifest',return_value=barman_fixture()), patch.object(operations,'run',side_effect=execute_with_resource_validation) as execute:
            operations.install_operators(self.a,operator_resources.load_profile())
        helm,reconciled,applied,rollout=execute.call_args_list
        self.assertEqual(reconciled.args[0][:8], ['kubectl','--context',self.a.context,'patch',
            'deployment/barman-cloud','-n','cnpg-system','--type=json'])
        self.assertEqual(reconciled.kwargs['timeout'],30)
        patch_body=json.loads(reconciled.args[0][-1])
        self.assertEqual([entry['op'] for entry in patch_body],['test','test','test','add'])
        self.assertEqual(patch_body[-1]['value'],operator_resources.load_profile()['resources']['barmanCloud'])
        self.assertEqual(admitted,operator_resources.load_profile()['resources']['barmanCloud'])
        self.assertIn('rollout',rollout.args[0])

    def test_barman_reconciliation_race_fails_without_retry_or_successful_rollout(self):
        import operator_resources
        from test_operator_resources import barman_fixture
        self.read.return_value['spec']['template']['spec']['containers'][0]['resources']['limits']['cpu']='1'
        with patch.object(operations,'client_operator_manifest',return_value=barman_fixture()), patch.object(operations,'run',side_effect=[result(),RuntimeError('JSON patch test failed')]) as execute:
            with self.assertRaisesRegex(RuntimeError,'JSON patch test failed'):
                operations.install_operators(self.a,operator_resources.load_profile())
        self.assertEqual(execute.call_count,2)
        self.assertNotIn('apply',str(execute.call_args_list))
        self.assertNotIn('rollout',str(execute.call_args_list))

    def test_barman_read_or_apply_failure_does_not_attempt_resource_patch_or_rollout(self):
        import operator_resources
        from test_operator_resources import barman_fixture
        for failure in ('read','apply'):
            with self.subTest(failure=failure):
                self.read.side_effect=RuntimeError('bounded GET failed') if failure=='read' else None
                effect=[result(),RuntimeError('SSA conflict')] if failure=='apply' else None
                with patch.object(operations,'client_operator_manifest',return_value=barman_fixture()), patch.object(operations,'run',side_effect=effect,return_value=result()) as execute:
                    with self.assertRaises(RuntimeError):
                        operations.install_operators(self.a,operator_resources.load_profile())
                self.assertEqual(execute.call_count,1 if failure=='read' else 2)
                self.assertNotIn('patch',str(execute.call_args_list))
                self.assertNotIn('rollout',str(execute.call_args_list))

    def test_fresh_barman_install_applies_profile_without_precreation_patch(self):
        import operator_resources
        from test_operator_resources import barman_fixture
        self.read.return_value=None
        with patch.object(operations,'client_operator_manifest',return_value=barman_fixture()), patch.object(operations,'run',return_value=result()) as execute:
            operations.install_operators(self.a,operator_resources.load_profile())
        helm,applied,rollout=execute.call_args_list
        self.assertIn('apply',applied.args[0])
        self.assertNotIn('patch',str(execute.call_args_list))
        self.assertEqual(json.loads(applied.kwargs['data'])['items'][1]['spec']['template']['spec']['containers'][0]['resources'],
                         operator_resources.load_profile()['resources']['barmanCloud'])

    def test_existing_barman_read_is_bounded_and_absence_differs_from_api_failure(self):
        # Bypass only this class's installer-level mock to exercise the real GET.
        self.deployment_read.stop()
        from test_operator_resources import live_barman_fixture
        for stdout,expected in [('',None), (' \n',None), (json.dumps(live_barman_fixture()),live_barman_fixture())]:
            with self.subTest(stdout=stdout), patch.object(operations,'run',return_value=result(stdout)) as execute:
                self.assertEqual(operations.existing_barman_deployment(self.a),expected)
            execute.assert_called_once_with(['kubectl','--context',self.a.context,'get','deployment/barman-cloud',
                '-n','cnpg-system','--ignore-not-found','-o','json'],timeout=30)
        with patch.object(operations,'run',side_effect=RuntimeError('API forbidden')), self.assertRaisesRegex(RuntimeError,'API forbidden'):
            operations.existing_barman_deployment(self.a)

    def test_replay_guard_blocks_operators_before_manifest_read_or_mutation(self):
        import replay
        with patch.object(operations, 'verify_context'), patch.object(replay, 'guard', side_effect=ValueError('active replay')), patch.object(operations, 'client_operator_manifest') as read, patch.object(operations, 'run') as execute, self.assertRaisesRegex(ValueError, 'active replay'):
            self.invoke('deploy-operators')
        read.assert_not_called()
        execute.assert_not_called()

    def test_client_manifest_download_is_client_only_and_accepts_json_stream(self):
        from test_operator_resources import barman_fixture
        fixture=barman_fixture()
        stream='\n'.join(json.dumps(item) for item in fixture['items'])
        with patch.object(operations,'run',return_value=result(stream)) as execute:
            self.assertEqual(operations.client_operator_manifest(self.a),fixture)
        renderer=execute.call_args.args[0]
        self.assertEqual(renderer[:3],['kubectl','--context',self.a.context])
        self.assertIn('--local',renderer)
        self.assertIn('--type=merge',renderer)
        self.assertEqual(renderer[renderer.index('-p')+1],'{}')
        self.assertIn('https://github.com/cloudnative-pg/plugin-barman-cloud/releases/download/v0.15.1/manifest.yaml',renderer)

    def test_report_verifies_selected_context_and_does_not_install(self):
        import operator_report
        report={'readOnly': True}
        with patch.object(operations, 'verify_context') as verify, patch.object(operator_report, 'collect', return_value=report) as collect, patch.object(operations, 'run') as execute, patch.object(operations.sys, 'argv', ['operations.py', 'operator-resource-report']), contextlib.redirect_stdout(io.StringIO()) as output:
            operations.main()
        verify.assert_called_once()
        self.assertEqual(collect.call_args.args[0].context, self.a.context)
        self.assertIs(collect.call_args.args[1], operations.value)
        self.assertEqual(json.loads(output.getvalue()), report)
        execute.assert_not_called()

    def test_lease_report_forwards_previous_snapshot_and_bounds_subprocess_reads(self):
        import operator_leases
        previous="/tmp/operator's prior; snapshot.json"
        query=['kubectl','--context',self.a.context,'get','leases.coordination.k8s.io']
        def collect(a, read):
            self.assertEqual(a.context,self.a.context)
            self.assertEqual(a.previous_json,previous)
            self.assertEqual(read(query),{'items':[]})
            return {'readOnly':True}
        with patch.object(operations,'verify_context') as verify, patch.object(operator_leases,'collect',side_effect=collect), patch.object(operations,'value',return_value={'items':[]}) as value, patch.object(operations,'run') as execute, patch.object(operations.sys,'argv',['operations.py','operator-lease-report','--operator-previous-snapshot',previous]), contextlib.redirect_stdout(io.StringIO()) as output:
            operations.main()
        verify.assert_called_once()
        value.assert_called_once_with(query,timeout=30)
        execute.assert_not_called()
        self.assertEqual(json.loads(output.getvalue()),{'readOnly':True})

    def test_lease_report_refuses_unverified_cluster_before_collecting(self):
        import operator_leases
        with patch.object(operations,'verify_context',side_effect=ValueError('wrong cluster')), patch.object(operator_leases,'collect') as collect, self.assertRaisesRegex(ValueError,'wrong cluster'):
            self.invoke('operator-lease-report')
        collect.assert_not_called()


class WebhookFirewallTests(unittest.TestCase):
    NETWORK = "https://www.googleapis.com/compute/v1/projects/ben-gcloud/global/networks/aggro"
    SUBNET = "https://www.googleapis.com/compute/v1/projects/ben-gcloud/regions/us-central1/subnetworks/aggro"

    def setUp(self):
        self.a = arguments()
        process = patch.object(operations.subprocess, "run", side_effect=AssertionError("unexpected real cloud subprocess"))
        process.start()
        self.addCleanup(process.stop)

    @classmethod
    def psc_fixture(cls):
        cluster = {"name": "aggro", "autopilot": {"enabled": True}, "network": cls.NETWORK, "subnetwork": cls.SUBNET, "privateClusterConfig": {"privateEndpoint": "10.60.0.2"}}
        rule = {"name": "gke-aggro-01234567-vms", "network": cls.NETWORK, "direction": "INGRESS", "sourceRanges": ["10.60.0.0/20"], "targetTags": ["gke-aggro-01234567-node"], "allowed": [{"IPProtocol": "tcp", "ports": ["1-65535"]}], "disabled": False}
        subnet = {"selfLink": cls.SUBNET, "network": cls.NETWORK, "ipCidrRange": "10.60.0.0/20"}
        return cluster, [rule], subnet

    @classmethod
    def legacy_fixture(cls):
        cluster, rules, subnet = cls.psc_fixture()
        cluster["privateClusterConfig"] = {"privateEndpoint": "172.16.0.2", "masterIpv4CidrBlock": "172.16.0.0/28"}
        rules[0].update(name="gke-aggro-01234567-master", sourceRanges=["172.16.0.0/28"], allowed=[{"IPProtocol": "tcp", "ports": ["443", "10250"]}])
        return cluster, rules, subnet

    def configure(self, fixture, existing=None):
        def execute(argv, **kwargs):
            if "describe" in argv:
                return result(json.dumps(existing) if existing is not None else "", returncode=0 if existing is not None else 1)
            return result()
        values = list(fixture) if not fixture[1] or not any(str(r.get("name", "")).endswith("-master") for r in fixture[1] if isinstance(r, dict)) else list(fixture[:2])
        with patch.object(operations, "value", side_effect=values), patch.object(operations, "run", side_effect=execute) as calls:
            operations.configure_webhook_firewall(self.a)
        return [call.args[0] for call in calls.call_args_list]

    def test_observed_psc_path_is_verified_without_firewall_mutation(self):
        self.assertEqual(self.configure(self.psc_fixture()), [])

    def test_psc_accepts_short_cluster_network_references(self):
        fixture = self.psc_fixture()
        fixture[0].update(network="aggro", subnetwork="aggro")
        self.assertEqual(self.configure(fixture), [])

    def test_psc_accepts_exact_tcp_port_and_unrestricted_tcp(self):
        for permission in [{"IPProtocol": "tcp", "ports": ["9443"]}, {"IPProtocol": "tcp"}]:
            fixture = self.psc_fixture()
            fixture[1][0]["allowed"] = [permission]
            with self.subTest(permission=permission):
                self.assertEqual(self.configure(fixture), [])

    def test_psc_rejects_foreign_subnet_network_or_rule_direction(self):
        for variant in ["foreign cluster network", "foreign cluster subnet", "foreign subnet network", "foreign subnet selflink", "foreign rule network", "egress rule"]:
            fixture = self.psc_fixture()
            cluster, rules, subnet = fixture
            if variant == "foreign cluster network": cluster["network"] = self.NETWORK.replace("/aggro", "/foreign")
            elif variant == "foreign cluster subnet": cluster["subnetwork"] = self.SUBNET.replace("/aggro", "/foreign")
            elif variant == "foreign subnet network": subnet["network"] = self.NETWORK.replace("/aggro", "/foreign")
            elif variant == "foreign subnet selflink": subnet["selfLink"] = self.SUBNET.replace("/aggro", "/foreign")
            elif variant == "foreign rule network": rules[0]["network"] = self.NETWORK.replace("/aggro", "/foreign")
            else: rules[0]["direction"] = "EGRESS"
            with self.subTest(variant=variant), self.assertRaises(ValueError):
                self.configure(fixture)

    def test_psc_rejects_disabled_missing_tcp_port_or_ambiguous_rule(self):
        for variant in ["disabled", "empty tags", "wrong source", "port443", "udp9443", "missing allowed", "duplicate"]:
            fixture = self.psc_fixture()
            rules = fixture[1]
            if variant == "disabled": rules[0]["disabled"] = True
            elif variant == "empty tags": rules[0]["targetTags"] = []
            elif variant == "wrong source": rules[0]["sourceRanges"] = ["10.60.0.0/16"]
            elif variant == "port443": rules[0]["allowed"] = [{"IPProtocol": "tcp", "ports": ["443"]}]
            elif variant == "udp9443": rules[0]["allowed"] = [{"IPProtocol": "udp", "ports": ["9443"]}]
            elif variant == "missing allowed": rules[0].pop("allowed")
            else: rules.append(copy.deepcopy(rules[0]))
            with self.subTest(variant=variant), self.assertRaises(ValueError):
                self.configure(fixture)

    def test_psc_malformed_rule_fails_cleanly(self):
        for malformed in [{}, {"name": None}, {"name": "gke-aggro-hash-vms", "allowed": None}, {"name": "gke-aggro-hash-vms", "allowed": [None]}, {"name": "gke-aggro-hash-vms", "allowed": [{"IPProtocol": "tcp", "ports": None}]}, {"name": "gke-aggro-hash-vms", "allowed": [{"IPProtocol": "tcp", "ports": ["invalid"]}]}, {"name": "gke-aggro-hash-vms", "allowed": [{"IPProtocol": "tcp", "ports": ["1-2-3"]}]}, {"name": "gke-aggro-hash-vms", "allowed": [{"IPProtocol": "tcp", "ports": [1]}]}]:
            fixture = self.psc_fixture()
            fixture[1][0].update(malformed)
            if not malformed: fixture[1][0].clear()
            with self.subTest(malformed=malformed), self.assertRaises(ValueError):
                self.configure(fixture)

    def test_psc_rejects_missing_or_foreign_endpoint_and_legacy_missing_rule(self):
        for private in [{}, {"privateEndpoint": "10.99.0.2"}, {"privateEndpoint": "not-an-ip"}, {"privateEndpoint": "10.60.0.2", "masterIpv4CidrBlock": "172.16.0.0/28"}]:
            fixture = self.psc_fixture()
            fixture[0]["privateClusterConfig"] = private
            with self.subTest(private=private), self.assertRaises(ValueError):
                self.configure(fixture)

    def test_legacy_creates_scoped_rule_and_updates_existing_rule_without_widening(self):
        existing = {"name": "aggro-control-plane-webhooks", "network": self.NETWORK, "direction": "INGRESS", "sourceRanges": ["0.0.0.0/0"], "targetTags": ["old-tag"], "disabled": True}
        for current, action in [(None, "create"), (existing, "update")]:
            with self.subTest(action=action):
                calls = self.configure(self.legacy_fixture(), current)
                mutation = calls[-1]
                self.assertIn(action, mutation)
                self.assertEqual(mutation[mutation.index("--source-ranges") + 1], "172.16.0.0/28")
                self.assertEqual(mutation[mutation.index("--target-tags") + 1], "gke-aggro-01234567-node")
                self.assertIn("--allow=tcp:9443", mutation)
                if current:
                    self.assertIn("--no-disabled", mutation)

    def test_legacy_rejects_disabled_foreign_broad_or_ambiguous_master_rule(self):
        for variant in ["disabled", "foreign network", "egress", "broad source", "duplicate"]:
            fixture = self.legacy_fixture()
            rules = fixture[1]
            if variant == "disabled": rules[0]["disabled"] = True
            elif variant == "foreign network": rules[0]["network"] = self.NETWORK.replace("/aggro", "/foreign")
            elif variant == "egress": rules[0]["direction"] = "EGRESS"
            elif variant == "broad source": rules[0]["sourceRanges"] = ["0.0.0.0/0"]
            else: rules.append(copy.deepcopy(rules[0]))
            with self.subTest(variant=variant), self.assertRaises(ValueError):
                self.configure(fixture)

    def test_legacy_rejects_existing_custom_firewall_foreign_identity(self):
        for existing in [{"network": self.NETWORK.replace("/aggro", "/foreign"), "direction": "INGRESS"}, {"network": self.NETWORK, "direction": "EGRESS"}]:
            with self.subTest(existing=existing), self.assertRaises(ValueError):
                self.configure(self.legacy_fixture(), existing)



class ConsoleOperatorTests(unittest.TestCase):
    setUp=OperatorTests.setUp
    secret_env=OperatorTests.secret_env
    def console_args(self):
        return arguments(console_host='console.aggro.pro',console_namespaces=operations.resources.CONSOLE_DEFAULT_NAMESPACES,console_ogmios_cidrs='8.8.8.8/32')

    def test_console_commands_reject_unsafe_provider_ranges_before_side_effects(self):
        for command in ['console-image-build','console-image-push','console-release',
                        'console-secrets','console-bootstrap','console-render','console-infra',
                        'console-migrate','deploy-console']:
            for cidr in ['0.0.0.0/0','8.0.0.0/6','224.0.0.0/4']:
                a=self.console_args();a.command=command;a.console_ogmios_cidrs=cidr
                with self.subTest(command=command,cidr=cidr), \
                     patch.object(operations,'console_image_reference') as record, \
                     patch.object(operations,'verify_context') as context, \
                     patch.object(operations,'console_publish') as publish, \
                     patch.object(operations,'console_secret') as secret, \
                     patch.object(operations,'apply') as apply, \
                     patch.object(operations,'run') as run:
                    with self.assertRaises(ValueError): operations.console_execute(a)
                    for boundary in [record,context,publish,secret,apply,run]: boundary.assert_not_called()

    def test_ordinary_secret_ignores_console_config_without_distributing_it(self):
        env=self.secret_env() | {'CONSOLE_PASSWORD_HASH':'$argon2id$v=19$literal','DB_CONSOLE_WEB_PASSWORD':'web'*12,'DB_CONSOLE_COLLECTOR_PASSWORD':'collector'*6}
        with patch.object(operations,'verify_context'),patch.object(operations,'read_env',return_value=env),patch.object(operations,'apply') as apply,patch.object(operations,'run',return_value=result(returncode=1)),contextlib.redirect_stdout(io.StringIO()):
            operations.secret(self.a)
        objects=apply.call_args_list[1].args[1]
        self.assertNotIn('console', {o['metadata']['namespace'] for o in objects})
        for item in objects:
            self.assertFalse(any(k.startswith('CONSOLE_') or 'CONSOLE' in k for k in item['stringData']))
            self.assertNotIn(env['CONSOLE_PASSWORD_HASH'],item['stringData'].values())

    def test_console_secret_recipients_are_minimal_literal_and_encoded(self):
        a=self.console_args();env=self.secret_env() | {'CONSOLE_PASSWORD_HASH':'$argon2id$v=19$literal$(never-execute)','DB_CONSOLE_WEB_PASSWORD':"web/@'$(never-execute)"*3,'DB_CONSOLE_COLLECTOR_PASSWORD':'collector:/@?#secret'*3}
        def execute(argv,**kwargs):
            if 'secret' in argv and 'get' in argv: return result(json.dumps({'metadata':{'resourceVersion':'7'}}))
            return result(returncode=1)
        with patch.object(operations,'verify_context'),patch.object(operations,'read_env',return_value=env),patch.object(operations,'apply') as apply,patch.object(operations,'run',side_effect=execute) as run,contextlib.redirect_stdout(io.StringIO()) as output:
            operations.console_secret(a)
        objects=apply.call_args.args[1]
        web=next(o['stringData'] for o in objects if o['metadata']['name']=='backend-admin')
        collector=next(o['stringData'] for o in objects if o['metadata']['name']=='backend-admin-collector')
        self.assertEqual(set(web),{'DATABASE_URL','CONSOLE_PASSWORD_HASH'})
        self.assertEqual(set(collector),{'DATABASE_URL','OGMIOS_URL','OGMIOS_API_KEY'})
        self.assertEqual(web['CONSOLE_PASSWORD_HASH'],env['CONSOLE_PASSWORD_HASH'])
        for role,data in [('WEB',web),('COLLECTOR',collector)]:
            uri=urlparse(data['DATABASE_URL'])
            self.assertEqual(uri.username,'aggro_console_'+role.lower())
            self.assertEqual(unquote(uri.password),env['DB_CONSOLE_'+role+'_PASSWORD'])
        visible=output.getvalue()+str([call.args for call in run.call_args_list])
        for key in ['CONSOLE_PASSWORD_HASH','DB_CONSOLE_WEB_PASSWORD','DB_CONSOLE_COLLECTOR_PASSWORD','OGMIOS_API_KEY']:
            self.assertNotIn(env[key],visible)
        replacements=[call for call in run.call_args_list if 'replace' in call.args[0]]
        self.assertEqual(len(replacements),2)
        for call in replacements:
            self.assertTrue(call.kwargs['private'])
            self.assertEqual(json.loads(call.kwargs['data'])['metadata']['resourceVersion'],'7')

    def test_console_roles_patch_preserves_existing_roles(self):
        a=self.console_args();existing=[{'name':'aggro_api'}]
        with patch.object(operations,'value',return_value={'metadata':{'resourceVersion':'9'},'spec':{'managed':{'roles':existing}}}),patch.object(operations,'run',return_value=result()) as run:
            operations.console_database_roles(a)
        edits=json.loads(run.call_args.args[0][-1])
        self.assertEqual(edits[0],{'op':'test','path':'/metadata/resourceVersion','value':'9'})
        self.assertEqual({e['value']['name'] for e in edits[1:]},{'aggro_console_web','aggro_console_collector'})
        self.assertTrue(all(e['path']=='/spec/managed/roles/-' for e in edits[1:]))

    def test_console_record_does_not_change_three_image_contract(self):
        a=self.console_args();self.assertEqual(len(operations.IMAGE_SERVICES),3)
        self.assertEqual(operations.console_release_file(a).name,'console-v0.1.0.json')
        record={k:getattr(a,k) for k in ['project','region','cluster','console_host','console_namespaces','console_ogmios_cidrs']}
        record['images']={'admin-console':a.registry+'/admin-console@sha256:'+'a'*64}
        with patch.object(Path,'read_text',return_value=json.dumps(record)):
            operations.console_image_reference(a)
        self.assertEqual(a.console_image,record['images']['admin-console'])
        record['images']['admin-console']=a.registry+'/admin-console:latest'
        with patch.object(Path,'read_text',return_value=json.dumps(record)),self.assertRaises(ValueError): operations.console_image_reference(a)


    def test_console_migrate_reconciles_late_roles_with_migrator_job(self):
        a=self.console_args();a.command='console-migrate';a.console_image=a.registry+'/admin-console@sha256:'+'a'*64
        with patch.object(operations,'console_image_reference',return_value={}),patch.object(operations,'verify_context'),patch.object(operations,'value',return_value={'items':[{'metadata':{'name':'primary'}}]}),patch.object(operations,'run',return_value=result('2')),patch.object(operations,'migrate') as migrate,patch.object(operations,'apply') as apply,patch.object(operations,'wait_job') as wait,patch.object(operations,'console_diagnostic_binding') as binding:
            operations.console_execute(a)
        migrate.assert_called_once_with(a)
        job=apply.call_args.args[1][0];pod=job['spec']['template']['spec']
        self.assertEqual(pod['serviceAccountName'],'migrator')
        self.assertFalse(pod['automountServiceAccountToken'])
        self.assertEqual(pod['containers'][0]['args'],['console-grants'])
        self.assertEqual(pod['containers'][0]['image'],a.console_image)
        self.assertIn({'secretRef':{'name':'backend-migrator'}},pod['containers'][0]['envFrom'])
        wait.assert_called_once()
        binding.assert_called_once_with(a)

    def test_console_index_preparation_is_fixed_nontransactional_operator_sql(self):
        a=self.console_args()
        with patch.object(operations,'value',return_value={'items':[{'metadata':{'name':'primary'}}]}),patch.object(operations,'run',return_value=result()) as run:
            operations.console_prepare_indexes(a)
        argv=run.call_args.args[0]
        self.assertIn('primary',argv)
        self.assertIn('ON_ERROR_STOP=1',argv)
        sql=run.call_args.kwargs['data']
        self.assertEqual(sql,(operations.ROOT/'deploy/gke/console-indexes.sql').read_text())
        self.assertEqual(sql.count('CREATE INDEX CONCURRENTLY IF NOT EXISTS'),10)
        self.assertIn('i.indisvalid AND i.indisready',sql)
        self.assertNotIn('DROP INDEX',sql)
        self.assertEqual(sql.count('CREATE STATISTICS IF NOT EXISTS'),2)
        self.assertIn('ANALYZE public.indexer_jobs;',sql)
        self.assertIn('ANALYZE public.work_windows;',sql)
        self.assertIn('\\if :console_tables_exist',sql)
        self.assertIn('both operational tables or a fresh database',sql)
        self.assertNotIn('BEGIN;',sql)
        with patch.object(operations,'value',return_value={'items':[]}),patch.object(operations,'run') as run,self.assertRaises(ValueError):
            operations.console_prepare_indexes(a)
        run.assert_not_called()

    def test_console_diagnostic_binding_is_fixed_operator_sql(self):
        a=self.console_args()
        with patch.object(operations,'value',return_value={'items':[{'metadata':{'name':'primary'}}]}),patch.object(operations,'run',return_value=result()) as run:
            operations.console_diagnostic_binding(a)
        argv=run.call_args.args[0]
        self.assertIn('primary',argv)
        self.assertIn('postgres',argv)
        self.assertNotIn('-c',argv[argv.index('psql'):])
        self.assertIn('ON_ERROR_STOP=1',argv)
        sql=run.call_args.kwargs['data']
        self.assertEqual(sql,(operations.ROOT/'deploy/gke/console-diagnostics.sql').read_text())
        self.assertIn('NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE',sql)
        self.assertIn('REVOKE CREATE ON SCHEMA',sql)
        self.assertIn('FROM PUBLIC,aggro_console_web',sql)
        with patch.object(operations,'value',return_value={'items':[]}),patch.object(operations,'run') as run,self.assertRaises(ValueError):
            operations.console_diagnostic_binding(a)
        run.assert_not_called()

    def test_console_secret_rejects_non_https_port_before_mutation(self):
        env=self.secret_env() | {'CONSOLE_PASSWORD_HASH':'$argon2id$v=19$literal','DB_CONSOLE_WEB_PASSWORD':'web'*12,'DB_CONSOLE_COLLECTOR_PASSWORD':'collector'*6}
        for url in ['https://ogmios.example:9443','https://ogmios.example:0','https://ogmios.example:invalid','https://ogmios.example:65536']:
            with self.subTest(url=url),patch.object(operations,'verify_context'),patch.object(operations,'read_env',return_value=env | {'OGMIOS_URL':url}),patch.object(operations,'apply') as apply,self.assertRaisesRegex(ValueError,'HTTPS port 443'):
                operations.console_secret(self.console_args())
            apply.assert_not_called()

if __name__ == "__main__":
    unittest.main()

class PublicReadinessTests(unittest.TestCase):
    def setUp(self):
        self.a=arguments()
        self.config={'network':'mainnet','networkMagic':764824073,'apiOrigin':'https://api.aggro.pro','storefrontOrigin':'https://aggro.pro','release':None,'tradingAvailable':False}

    def objects(self,ready=True,generation=1):
        def condition(kind,observed=1):return {'type':kind,'status':'True' if ready else 'False','observedGeneration':observed}
        return {'items':[
            {'kind':'Gateway','metadata':{'name':'api','generation':generation},'status':{'conditions':[condition('Programmed')]}},
            {'kind':'HTTPRoute','metadata':{'name':'api','generation':generation},'status':{'parents':[{'controllerName':'networking.gke.io/gateway','parentRef':{'name':'api','sectionName':'https'},'conditions':[condition(k) for k in ['Accepted','ResolvedRefs','Reconciled']]}]}},
            {'kind':'HealthCheckPolicy','metadata':{'name':'api','generation':generation},'status':{'conditions':[condition('Attached')]}}
        ]}

    def test_waits_for_route_before_public_requests_and_verifies_release_object(self):
        self.a.contract_release='{"network":"mainnet","id":"release-1"}'
        self.config.update(release=json.loads(self.a.contract_release),tradingAvailable=True)
        with patch.object(operations,'value',side_effect=[self.objects(False),self.objects()]),patch.object(operations,'public_json',side_effect=[{'ok':True},self.config]) as fetch,patch.object(operations.time,'sleep') as sleep,contextlib.redirect_stdout(io.StringIO()):
            operations.wait_public_api(self.a)
        self.assertEqual(fetch.call_count,2)
        sleep.assert_called_once_with(5)

    def test_stale_generation_does_not_use_old_ready_conditions(self):
        with patch.object(operations,'value',return_value=self.objects(generation=2)),patch.object(operations,'public_json') as fetch:
            self.assertFalse(operations.public_ready(self.a))
        fetch.assert_not_called()

    def test_installed_release_can_be_ready_before_registry_initialization(self):
        self.a.contract_release='{"network":"mainnet","id":"release-1"}'
        config=self.config|{'release':json.loads(self.a.contract_release),'tradingAvailable':False}
        for available in [False,True]:
            with self.subTest(available=available),patch.object(operations,'value',return_value=self.objects()),patch.object(operations,'public_json',side_effect=[{'ok':True},config|{'tradingAvailable':available}]):
                self.assertTrue(operations.public_ready(self.a))
        for bad in [None,'false',0,1]:
            with self.subTest(bad=bad),patch.object(operations,'value',return_value=self.objects()),patch.object(operations,'public_json',side_effect=[{'ok':True},config|{'tradingAvailable':bad}]):
                self.assertFalse(operations.public_ready(self.a))

    def test_configuration_health_and_release_mismatch_fail_readiness(self):
        for key,bad in [('network','preprod'),('networkMagic',1),('apiOrigin','https://other.example'),('storefrontOrigin','https://other.example'),('release',{}),('tradingAvailable',True)]:
            with self.subTest(key=key),patch.object(operations,'value',return_value=self.objects()),patch.object(operations,'public_json',side_effect=[{'ok':True},self.config|{key:bad}]):
                self.assertFalse(operations.public_ready(self.a))
        with patch.object(operations,'value',return_value=self.objects()),patch.object(operations,'public_json',return_value={'ok':False}):
            self.assertFalse(operations.public_ready(self.a))

    def test_gateway_500_and_html_retried_until_ready(self):
        from urllib.error import HTTPError
        for failure in [HTTPError('https://api.aggro.pro',500,'Gateway fallback',None,None),ValueError('HTML')]:
            with self.subTest(failure=type(failure).__name__),patch.object(operations,'public_ready',side_effect=[failure,True]),patch.object(operations.time,'sleep') as sleep,contextlib.redirect_stdout(io.StringIO()):
                operations.wait_public_api(self.a)
            sleep.assert_called_once_with(5)

    def test_timeout_does_not_report_rollout_success(self):
        with patch.object(operations.time,'monotonic',side_effect=[0,601]),patch.object(operations,'public_ready') as ready,contextlib.redirect_stdout(io.StringIO()),self.assertRaises(ValueError):
            operations.wait_public_api(self.a)
        ready.assert_not_called()

    def test_control_plane_read_is_bounded_and_timeout_is_secret_safe(self):
        import subprocess
        with patch.object(operations,'subprocess') as process:
            process.TimeoutExpired=subprocess.TimeoutExpired
            process.run.side_effect=subprocess.TimeoutExpired(['kubectl','private-placeholder'],15,output='private output',stderr='private stderr')
            with self.assertRaisesRegex(RuntimeError,'^Command timed out: kubectl$'):
                operations.public_ready(self.a)
        self.assertEqual(process.run.call_args.kwargs['timeout'],15)
        self.assertIn('--request-timeout=10s',process.run.call_args.args[0])

    def test_json_http_checks_limit_status_mime_and_redirect_policy(self):
        from email.message import Message
        from unittest.mock import MagicMock
        for status,mime,raw,accepted in [(200,'application/json',b'{"ok":true}',True),(500,'application/json',b'{}',False),(200,'text/html',b'<html>',False),(200,'application/json',b'[]',False),(200,'application/json',b'{',False),(200,'application/json',b' '*1048577,False)]:
            response=MagicMock();response.__enter__.return_value=response;response.status=status;response.headers=Message();response.headers['Content-Type']=mime;response.read.return_value=raw
            opener=MagicMock();opener.open.return_value=response
            with self.subTest(status=status,mime=mime,length=len(raw)),patch.object(operations,'build_opener',return_value=opener) as build:
                if accepted:self.assertEqual(operations.public_json('https://api.aggro.pro/health/ready'),{'ok':True})
                else:
                    with self.assertRaises(ValueError):operations.public_json('https://api.aggro.pro/health/ready')
            self.assertIsInstance(build.call_args.args[0],operations.NoRedirect)
            self.assertEqual(opener.open.call_args.kwargs,{'timeout':5})
            self.assertEqual(operations.NoRedirect().redirect_request(None,None,302,'',{},'https://other.example'),None)
