import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('render_blueprint', Path(__file__).with_name('render-blueprint.py'))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class BlueprintTest(unittest.TestCase):
    def test_roles_boundaries_and_single_digest(self):
        image = 'docker.io/example/aggro-backend@sha256:' + '1' * 64
        result = module.blueprint(image, 'Aggro pull', 'dpg-example-a')
        self.assertNotIn('databases', result)
        self.assertEqual(result['previews']['generation'], 'off')
        services = result['services']
        self.assertEqual(len(services), 5)
        self.assertEqual([s['dockerCommand'] for s in services], [
            '/app/entrypoint ' + role for role in
            ('api', 'broker', 'fee-authorizer', 'admin', 'backup')])
        for service in services:
            self.assertEqual(service['image']['url'], image)
            self.assertEqual(service['region'], 'ohio')
            env = {entry['key']: entry for entry in service['envVars']}
            self.assertEqual(env['MARKET_IS_LIVE']['value'], 'false')
            self.assertEqual(env['DATABASE_CONNECTION_MODE']['value'], 'render-private-tls')
            self.assertIs(env['DATABASE_URL']['sync'], False)
            self.assertNotIn('fromDatabase', env['DATABASE_URL'])
            if service['dockerCommand'] != '/app/entrypoint broker':
                self.assertNotIn('BROKER_MODE', env)
                self.assertNotIn('OGMIOS_API_KEY', env)
                self.assertNotIn('UTXORPC_API_KEY', env)
            else:
                self.assertEqual(env['BROKER_MODE']['value'], 'standby')
                self.assertEqual(env['HISTORY_SOURCE']['value'], 'adder')
                self.assertEqual(env['UTXORPC_ORIGINAL_CBOR_VERIFIED']['value'], 'false')
                self.assertEqual(env['UTXORPC_METERING_VERIFIED']['value'], 'false')
                self.assertIs(env['UTXORPC_URL']['sync'], False)
            self.assertNotIn('AWS_KMS_KEY_ARN', env)
            self.assertNotIn('RENDER_API_KEY', env)
        self.assertEqual([s['type'] for s in services], ['web', 'pserv', 'pserv', 'web', 'cron'])

    def test_rejects_mutable_or_wrong_registry_and_database(self):
        for image in ['docker.io/example/aggro-backend:latest', 'ghcr.io/example/aggro-backend@sha256:' + '1' * 64]:
            with self.assertRaises(ValueError):
                module.blueprint(image, 'pull', 'dpg-example-a')
        with self.assertRaises(ValueError):
            module.blueprint('docker.io/example/aggro-backend@sha256:' + '1' * 64, 'pull', 'dpg-example-a.ohio-postgres.render.com')


if __name__ == '__main__':
    unittest.main()
