"""Recovery boundary tests; real PostgreSQL cases require explicit isolated CI URL."""
import json
import os
import shutil
import subprocess
import time
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch
from urllib.parse import urlsplit, urlunsplit

import replay
from test_resources import arguments


class ReplayBoundaryTests(unittest.TestCase):
    def setUp(self):
        self.a = arguments(); self.a.replay_id = 'qa123'; self.a.command = 'replay-verify'
        self.op = SimpleNamespace(run=Mock(), value=Mock(), kc=lambda a,*x: ['kubectl','--context',a.context,*x])
        self.r = replay.Replay(self.op, self.a)

    def test_identifiers_cannot_target_primary_or_inject_sql_shell(self):
        for value in ['', 'Aaa', '../aggro-pg', "a';DROP DATABASE aggro;--", 'a'*21]:
            with self.subTest(value=value), self.assertRaises(ValueError):
                replay.identity(SimpleNamespace(replay_id=value))
        self.assertEqual(self.r.name, 'aggro-replay-qa123')
        with self.assertRaises(ValueError): replay.swap_sql('aggro', 'aggro_archive_qa123', 1, 2)

    def test_state_save_updates_cas_version_and_does_not_drop_precondition(self):
        cm = {'metadata': {'resourceVersion': '1'}, 'data': {}}
        self.op.run.return_value = SimpleNamespace(stdout=json.dumps({'metadata': {'resourceVersion': '2'}, 'data': {}}))
        self.r.save(cm, {'phase': 'paused'})
        sent = json.loads(self.op.run.call_args.kwargs['data'])
        self.assertEqual(sent['metadata']['resourceVersion'], '1')
        self.assertEqual(cm['metadata']['resourceVersion'], '2')
        self.assertIn('-o', self.op.run.call_args.args[0])

    def test_phase_transition_rejects_unverified_cutover_without_mutation(self):
        with self.assertRaisesRegex(ValueError, 'refused'):
            self.r.phase({}, {'phase': 'running'}, ['verified'], 'cutting-over')
        self.op.run.assert_not_called()

    def test_partial_or_live_writer_blocks_publication(self):
        self.op.value.side_effect = [{'spec': {'replicas': 0}}, {'items': [{'metadata': {'name': 'late-worker'}}]}]
        with self.assertRaisesRegex(ValueError, 'stopped'): self.r.assert_stopped()

    def test_sql_uses_stdin_and_private_errors_not_argv(self):
        self.r.primary = Mock(return_value='aggro-replay-qa123-1')
        self.op.run.return_value = SimpleNamespace(stdout='ok')
        self.r.sql(self.r.name, "SELECT 'private-owner-content';", 'aggro')
        call = self.op.run.call_args
        self.assertNotIn('private-owner-content', ' '.join(call.args[0]))
        self.assertTrue(call.kwargs['private'])
        self.assertIn('standard_conforming_strings=on', call.kwargs['data'])

    def test_guard_fails_closed_for_every_in_progress_phase(self):
        for phase in ['preparing','running','verifying','paused','verified','cutting-over','cutover-awaiting-restore']:
            self.op.run.return_value = SimpleNamespace(stdout=json.dumps({'data': {'state.json': json.dumps({'phase': phase, 'id': 'qa123'})}}))
            with self.subTest(phase=phase), self.assertRaisesRegex(ValueError, 'fenced'): replay.guard(self.op, self.a)
        self.op.run.return_value = SimpleNamespace(stdout='')
        replay.guard(self.op, self.a)

    def test_replay_start_requires_restore_proof_before_fencing_or_start(self):
        self.a.command='replay-start'
        self.op.schema_compatible=Mock()
        self.op.require_restore=Mock(side_effect=ValueError('stale schema proof'))
        with patch.object(replay.Replay,'start') as start, self.assertRaisesRegex(ValueError,'stale schema proof'):
            replay.execute(self.op,self.a,{'operatorCommands':['replay-check']})
        start.assert_not_called()
        self.op.run.assert_not_called()
        self.op.value.assert_not_called()

    def test_resume_and_cutover_names_keep_archive_and_original_out_of_drop_operations(self):
        sql = replay.swap_sql('aggro_replay_qa123', 'aggro_archive_qa123', 123, 456)
        self.assertIn('BEGIN;', sql); self.assertIn('COMMIT;', sql)
        self.assertIn('IS DISTINCT FROM 123::oid', sql)
        self.assertNotIn('DROP', sql)
        self.assertIn('ALTER DATABASE aggro RENAME TO aggro_archive_qa123', sql)

    def test_owner_merge_excludes_chain_state_and_escapes_delimiter_content(self):
        row = owner_row()
        sql = replay.owner_merge_sql('collections', row)
        for field in ['owner_address','royalty_bps','catalog_cursor_slot','assets_complete','floor_lovelace']:
            self.assertNotIn(field, sql)
        self.assertIn("O''Reilly", sql)
        with self.assertRaises(ValueError): replay.owner_merge_sql('sales', {})

    def test_replay_workers_have_distinct_selectors_private_tls_and_existing_scoped_identity(self):
        objects = self.r.workers(1)
        for item in objects:
            spec = item['spec']['template']['spec']; container = spec['containers'][0]
            self.assertNotIn(item['metadata']['name'], ['chain-indexer','market-indexer','api'])
            self.assertEqual(item['spec']['selector']['matchLabels'], item['spec']['template']['metadata']['labels'])
            self.assertEqual(spec['volumes'][0]['configMap']['name'], self.r.name+'-ca')
            self.assertEqual(container['env'][0]['value'], self.r.name+'-rw.postgres.svc')
            self.assertNotIn('ports', container)
            self.assertTrue(spec['securityContext']['runAsNonRoot'])

    def test_failed_verification_remains_fenced_and_requires_resume(self):
        self.a.replay_slot='5000'
        state={'phase':'running'}; cm={}
        self.r.save=Mock(); self.r.stop=Mock(); self.r.fence=Mock()
        self.r.assert_stopped=Mock(); self.r.schema=Mock()
        self.r.check_job=Mock(side_effect=ValueError('incomplete replay'))
        with self.assertRaisesRegex(ValueError, 'incomplete replay'): self.r.verify(cm,state,{})
        self.assertEqual(state['phase'],'paused')
        self.assertEqual(self.r.fence.call_args.args,(self.r.name,))
        self.op.run.assert_not_called()

    def test_failed_restore_cannot_unfence_or_start_workloads(self):
        state={'phase':'cutover-awaiting-restore','replacementDatabaseOID':456}
        self.r.sql=Mock(return_value='456'); self.op.restore_check=Mock(side_effect=ValueError('restore failed'))
        self.op.apply=Mock()
        with self.assertRaisesRegex(ValueError,'restore failed'): self.r.finish({},state)
        self.op.apply.assert_not_called()
        self.assertEqual(self.r.sql.call_count,1)

    def test_replaced_database_cannot_finish_a_previously_verified_recovery(self):
        state={'phase':'cutover-awaiting-restore','replacementDatabaseOID':456}
        self.r.sql=Mock(return_value='789'); self.op.restore_check=Mock()
        with self.assertRaisesRegex(ValueError,'identity changed'): self.r.finish({},state)
        self.op.restore_check.assert_not_called()

    def test_checkpoint_revalidation_always_restores_fence_and_binds_exact_point(self):
        proof={'coverageSlot':5000,'chainSlot':5100,'chainHash':'a'*64}
        self.r.fence=Mock(); self.r.check_job=Mock(return_value=proof)
        self.assertEqual(self.r.reauthenticate({'proof':proof}),proof)
        self.assertEqual(self.r.fence.call_args.args,(self.r.name,))
        self.r.check_job.return_value=proof|{'chainHash':'b'*64}
        with self.assertRaisesRegex(ValueError,'point changed'): self.r.reauthenticate({'proof':proof})
        self.assertEqual(self.r.fence.call_args.args,(self.r.name,))

    def test_post_restore_fork_cannot_reopen_the_database(self):
        state={'phase':'cutover-awaiting-restore','replacementDatabaseOID':456}
        self.r.sql=Mock(return_value='456'); self.op.restore_check=Mock()
        self.r.reauthenticate=Mock(side_effect=ValueError('fork after restore')); self.op.apply=Mock()
        with self.assertRaisesRegex(ValueError,'fork after restore'): self.r.finish({},state)
        self.assertEqual(self.r.sql.call_count,1)
        self.op.apply.assert_not_called()

    def test_legacy_release_cannot_start_expensive_unverifiable_replay(self):
        with self.assertRaisesRegex(ValueError,'predates replay-check'):
            replay.execute(self.op,self.a,{})
        self.op.run.assert_not_called()


def owner_row():
    return dict(chain='cardano', policy_id='a'*56, title="O'Reilly \\ $tag$; SELECT 1;", description='signed\ncontent',
                logo='https://api.aggro.pro/media/'+'b'*32, banner='', socials={'website': 'https://example.com'},
                title_owner_set=True, media_owner_set=True, cms_revision=19)


@unittest.skipUnless(os.environ.get('REPLAY_TEST_DATABASE_URL'), 'explicit isolated PostgreSQL URL absent')
class ReplayPostgresTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.url = os.environ['REPLAY_TEST_DATABASE_URL']
        uri = urlsplit(cls.url)
        if uri.hostname not in ['127.0.0.1','localhost','::1'] or uri.path != '/aggro_go_ci' or uri.query or uri.fragment:
            raise ValueError('Recovery tests require the isolated loopback aggro_go_ci database')
        prefix = json.loads(os.environ.get('REPLAY_TEST_EXEC_JSON', '[]'))
        if not prefix and not shutil.which('psql'): raise ValueError('psql is required when recovery PostgreSQL tests are enabled')
        cls.argv = prefix + ['psql','-X','-v','ON_ERROR_STOP=1','-At','-d',cls.url]
        if cls.sql('SELECT current_database();').strip() != 'aggro_go_ci':
            raise ValueError('Recovery test database identity mismatch')

    @classmethod
    def sql(cls, text, check=True):
        result = subprocess.run(cls.argv, input=text, text=True, capture_output=True)
        if check and result.returncode: raise AssertionError(result.stderr)
        return result.stdout if check else result

    def test_owner_media_and_receipt_transfer_preserves_replayed_chain_values(self):
        row = owner_row()
        media = dict(id='b'*32, content_type='image/png', object_key='cardano/'+'a'*56+'/logo/hash', object_generation=42, content_hash='c'*64, size_bytes=123)
        receipt = dict(id='signed-owner-request', created_at=1791990000)
        # Temporary tables copy the real schema; application tables remain untouched.
        sql = r"""BEGIN;
SELECT pg_try_advisory_xact_lock(714903518) AS locked \gset
\if :locked
CREATE TEMP TABLE collections(LIKE public.collections INCLUDING ALL);
CREATE TEMP TABLE media(LIKE public.media INCLUDING ALL);
CREATE TEMP TABLE signed_write_receipts(LIKE public.signed_write_receipts INCLUDING ALL);
INSERT INTO collections(chain,policy_id,owner_address,royalty_bps,assets_complete,catalog_cursor_slot,body)
VALUES('cardano',repeat('a',56),'new-chain-owner',500,true,9999,'{"ownerAddress":"new-chain-owner","floorLovelace":"100"}');
"""
        sql += replay.owner_merge_sql('collections', row) + '\n'
        sql += replay.owner_merge_sql('media', media) + '\n' + replay.owner_merge_sql('signed_write_receipts', receipt) + '\n'
        sql += replay.owner_merge_sql('media', media) + '\n' + replay.owner_merge_sql('signed_write_receipts', receipt) + '\n'
        sql += r"""DO $$ BEGIN
IF NOT EXISTS(SELECT FROM collections WHERE owner_address='new-chain-owner' AND royalty_bps=500 AND assets_complete AND catalog_cursor_slot=9999 AND cms_revision=19 AND body->>'floorLovelace'='100' AND body->>'ownerAddress'='new-chain-owner' AND title LIKE 'O%Reilly%') THEN RAISE EXCEPTION 'owner merge corrupted replay'; END IF;
IF (SELECT count(*) FROM media WHERE object_generation=42)<>1 OR (SELECT count(*) FROM signed_write_receipts)<>1 THEN RAISE EXCEPTION 'immutable metadata/receipt loss'; END IF;
END $$; ROLLBACK;
\else
ROLLBACK; SELECT '__REPLAY_TEST_BUSY__';
\endif
"""
        deadline=time.monotonic()+120
        while '__REPLAY_TEST_BUSY__' in self.sql(sql):
            if time.monotonic()>deadline: self.fail('isolated database fixture lock timed out')
            time.sleep(0.025)

    def test_database_swap_is_atomic_and_retains_original_on_failure(self):
        # Dedicated test-only server. Refuse to touch any existing database using
        # these exact names; cleanup is restricted to OIDs created by this test.
        names = ['aggro','aggro_replay_qatest','aggro_archive_qatest']
        existing = self.sql("SELECT datname FROM pg_database WHERE datname IN ('aggro','aggro_replay_qatest','aggro_archive_qatest');").strip()
        if existing: raise ValueError('Recovery database names already exist; refusing destructive test')
        created = {}
        def data(database, statement):
            uri=urlsplit(self.url); argv=self.argv[:-1]+[urlunsplit((uri.scheme,uri.netloc,'/'+database,'',''))]
            return subprocess.run(argv,input=statement,text=True,capture_output=True,check=True).stdout.strip()
        try:
            for name in names[:2]:
                self.sql(f'CREATE DATABASE {name} CONNECTION LIMIT 0;')
                created[name] = int(self.sql(f"SELECT oid FROM pg_database WHERE datname='{name}';").strip())
            data('aggro', "CREATE TABLE sentinel(value text); INSERT INTO sentinel VALUES('original-history');")
            data('aggro_replay_qatest', "CREATE TABLE sentinel(value text); INSERT INTO sentinel VALUES('replayed-history');")
            swap = replay.swap_sql(names[1], names[2], created[names[0]], created[names[1]])
            failed = self.sql(swap.replace('ALTER DATABASE aggro_replay_qatest RENAME TO aggro;', 'SELECT 1/0;'), check=False)
            self.assertNotEqual(failed.returncode, 0)
            self.assertEqual(int(self.sql("SELECT oid FROM pg_database WHERE datname='aggro';").strip()), created['aggro'])
            self.assertEqual(self.sql("SELECT count(*) FROM pg_database WHERE datname='aggro_archive_qatest';").strip(), '0')
            self.assertEqual(data('aggro','SELECT value FROM sentinel;'),'original-history')
            self.sql(swap)
            self.assertEqual(int(self.sql("SELECT oid FROM pg_database WHERE datname='aggro';").strip()), created['aggro_replay_qatest'])
            self.assertEqual(int(self.sql("SELECT oid FROM pg_database WHERE datname='aggro_archive_qatest';").strip()), created['aggro'])
            self.assertEqual(data('aggro','SELECT value FROM sentinel;'),'replayed-history')
            self.assertEqual(data('aggro_archive_qatest','SELECT value FROM sentinel;'),'original-history')
        finally:
            for name in names:
                oid = self.sql(f"SELECT oid FROM pg_database WHERE datname='{name}';").strip()
                if oid and int(oid) in created.values(): self.sql(f'DROP DATABASE {name};')


if __name__ == '__main__': unittest.main()
