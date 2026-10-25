"""Secret-free manifest regression checks; no Kubernetes or cloud requests."""
import copy
import json
import unittest
from types import SimpleNamespace

import resources


def arguments(**overrides):
    values = dict(project="ben-gcloud", region="us-central1", cluster="aggro",
                  context="gke_ben-gcloud_us-central1_aggro", version="v0.1.0",
                  registry="us-central1-docker.pkg.dev/ben-gcloud/nft-market",
                  api_host="api.aggro.pro", storefront_host="aggro.pro",
                  media_bucket="ben-gcloud-nft-market-media", backup_bucket="ben-gcloud-nft-market-pg-backups",
                  db_size="200Gi", image="us-central1-docker.pkg.dev/ben-gcloud/nft-market/backend@sha256:" + "a" * 64,
                  gateway_ip="34.1.2.3", control_plane_cidr="172.16.0.0/28", contract_release=None,
                  env_file="unused.env", platform="linux/arm64", platforms="linux/amd64,linux/arm64")
    return SimpleNamespace(**(values | overrides))


class ManifestTests(unittest.TestCase):
    def test_gateway_drain_finishes_before_pod_termination(self):
        a=arguments()
        spec=resources.pod(a,'api','public')
        self.assertEqual(spec['containers'][0]['lifecycle']['preStop'],{'sleep':{'seconds':60}})
        self.assertGreaterEqual(spec['terminationGracePeriodSeconds'],60+35+5)
        policy=next(v for v in resources.applications(a) if v['kind']=='GCPBackendPolicy')
        self.assertEqual(policy['spec']['default']['connectionDraining'],{'drainingTimeoutSec':30})
        self.assertEqual(policy['spec']['default']['timeoutSec'],30)

    def setUp(self):
        self.a = arguments()
        self.infra = resources.infrastructure(self.a)

    def find(self, kind, name, namespace="postgres"):
        return next(v for v in self.infra if v["kind"] == kind and v["metadata"]["name"] == name and v["metadata"].get("namespace") == namespace)

    def test_each_service_and_migration_uses_its_own_digest(self):
        images={service:self.a.registry+'/'+service+'@sha256:'+str(i)*64 for i,service in enumerate(['public-api','cardano-chain-indexer','cardano-market-indexer'],1)}
        a=arguments(images=images)
        for command,namespace,service in [('api','public','public-api'),('chain-indexer','cardano','cardano-chain-indexer'),('market-indexer','cardano','cardano-market-indexer'),('migrate','postgres','public-api')]:
            with self.subTest(command=command):
                container=resources.pod(a,command,namespace)['containers'][0]
                self.assertEqual(container['image'],images[service])
                self.assertEqual(container['args'],[command])

    def test_namespace_scopes_and_no_secret_material(self):
        all_objects = self.infra + resources.applications(self.a)
        self.assertEqual({v["metadata"]["name"] for v in all_objects if v["kind"] == "Namespace"}, {"public", "cardano", "postgres"})
        for value in all_objects:
            with self.subTest(kind=value["kind"], name=value["metadata"]["name"]):
                self.assertNotEqual(value["kind"], "Secret")
                if value["kind"] != "Namespace":
                    self.assertIn(value["metadata"]["namespace"], {"public", "cardano", "postgres"})
        for namespace in resources.namespaces():
            self.assertEqual(namespace["metadata"]["labels"]["pod-security.kubernetes.io/enforce"], "restricted")
        self.assertNotIn("DATABASE_URL", json.dumps(all_objects))

    def test_database_private_single_instance_and_roles(self):
        pg = self.find("Cluster", "aggro-pg")["spec"]
        self.assertEqual(pg["instances"], 1)
        self.assertEqual(pg["imageName"], "ghcr.io/cloudnative-pg/postgresql:16.13")
        self.assertFalse(pg["enableSuperuserAccess"])
        self.assertEqual(pg["storage"], {"size": "200Gi", "storageClass": "premium-rwo"})
        self.assertEqual(pg["bootstrap"]["initdb"]["owner"], "aggro_migrator")
        for role in pg["managed"]["roles"]:
            self.assertIn(role["name"], {"aggro_api", "aggro_indexer", "aggro_authorizer"})
            for field in ["superuser", "createdb", "createrole"]:
                self.assertFalse(role[field])
        pooler = self.find("Pooler", "aggro-pooler")["spec"]
        self.assertEqual(pooler["pgbouncer"]["poolMode"], "transaction")
        self.assertEqual(pooler["serviceTemplate"]["spec"]["type"], "ClusterIP")
        self.assertEqual(pooler["instances"], 2)

    def test_replica_defaults_match_explicit_two(self):
        explicit=arguments(api_replicas=2,pooler_instances=2)
        self.assertEqual(resources.infrastructure(self.a),resources.infrastructure(explicit))
        for scope in ['all','api','indexers']:
            self.assertEqual(resources.applications(self.a,scope),resources.applications(explicit,scope))
        api=next(v for v in resources.applications(self.a) if v['kind']=='Deployment' and v['metadata']['name']=='api')
        self.assertEqual(api['spec']['replicas'],2)

    def test_replica_options_change_only_the_selected_owner_field(self):
        for api,pooler in [(1,2),(2,1),(1,1),(2,2)]:
            with self.subTest(api=api,pooler=pooler):
                a=arguments(api_replicas=api,pooler_instances=pooler)
                expected_infra=copy.deepcopy(self.infra)
                next(v for v in expected_infra if v['kind']=='Pooler')['spec']['instances']=pooler
                self.assertEqual(resources.infrastructure(a),expected_infra)
                for scope in ['all','api','indexers']:
                    expected=copy.deepcopy(resources.applications(self.a,scope))
                    for item in expected:
                        if item['kind']=='Deployment' and item['metadata']['name']=='api':
                            item['spec']['replicas']=api
                    self.assertEqual(resources.applications(a,scope),expected)

    def test_renderers_refuse_invalid_replica_values(self):
        for name in ['api_replicas','pooler_instances']:
            for value in [0,3,-1,True,False,None,1.0,'1','',[],{}]:
                with self.subTest(name=name,value=value):
                    a=arguments(**{name:value})
                    for render in [resources.infrastructure,resources.applications]:
                        with self.assertRaisesRegex(ValueError,name.upper()):
                            render(a)

    def test_tls_ca_mounts_and_plain_database_connections_rejected(self):
        pg = self.find("Cluster", "aggro-pg")["spec"]
        self.assertEqual(pg["postgresql"]["pg_hba"], ["hostnossl all all 0.0.0.0/0 reject", "hostnossl all all ::/0 reject"])
        self.assertIn("aggro-pooler.postgres.svc", pg["certificates"]["serverAltDNSNames"])
        for ns in ["public", "cardano", "postgres"]:
            config = self.find("ConfigMap", "backend-config", ns)["data"]
            self.assertEqual(config["DATABASE_SSL_CA_FILE"], "/db-ca/ca.crt")
            self.assertEqual(config["DATABASE_SSL_SERVERNAME"], "aggro-pg-rw.postgres.svc")
        for command, ns in [("api", "public"), ("chain-indexer", "cardano"), ("market-indexer", "cardano"), ("migrate", "postgres")]:
            spec = resources.pod(self.a, command, ns)
            self.assertIn({"name": "db-ca", "configMap": {"name": "database-ca"}}, spec["volumes"])
            self.assertIn({"name": "db-ca", "mountPath": "/db-ca", "readOnly": True}, spec["containers"][0]["volumeMounts"])

    def test_workload_identity_has_no_service_account_keys(self):
        api = self.find("ServiceAccount", "api", "public")
        self.assertEqual(api["metadata"]["annotations"]["iam.gke.io/gcp-service-account"], "aggro-media@ben-gcloud.iam.gserviceaccount.com")
        store = self.find("ObjectStore", "aggro-backups")["spec"]
        self.assertEqual(store["configuration"]["googleCredentials"], {"gkeEnvironment": True})
        self.assertEqual(store["retentionPolicy"], "7d")
        self.assertEqual(self.find("ScheduledBackup", "aggro-daily")["spec"]["method"], "plugin")
        self.assertNotIn("GOOGLE_APPLICATION_CREDENTIALS", json.dumps(self.infra))

    def test_full_backups_use_lz4_without_changing_wal_retention_or_database_resources(self):
        store = self.find("ObjectStore", "aggro-backups")["spec"]
        self.assertEqual(store["configuration"]["data"], {"compression": "lz4"})
        self.assertEqual(store["configuration"]["wal"], {"compression": "gzip"})
        self.assertEqual(store["retentionPolicy"], "7d")
        self.assertEqual(store["instanceSidecarConfiguration"]["resources"], {
            "requests": {"cpu": "250m", "memory": "512Mi"},
            "limits": {"cpu": "250m", "memory": "512Mi"}})
        cluster = self.find("Cluster", "aggro-pg")["spec"]
        self.assertEqual(cluster["instances"], 1)
        self.assertEqual(cluster["resources"], {
            "requests": {"cpu": "2", "memory": "8Gi"},
            "limits": {"cpu": "2", "memory": "8Gi"}})
        self.assertEqual(cluster["postgresql"]["parameters"]["archive_timeout"], "5min")
        self.assertEqual(self.find("ScheduledBackup", "aggro-daily")["spec"]["schedule"], "0 0 3 * * *")

    def test_network_denies_then_allows_only_explicit_ports(self):
        for ns in ["public", "cardano", "postgres"]:
            deny = self.find("NetworkPolicy", "default-deny", ns)["spec"]
            self.assertEqual(deny, {"podSelector": {}, "policyTypes": ["Ingress", "Egress"]})
            dns = self.find("NetworkPolicy", "dns", ns)["spec"]["egress"]
            self.assertEqual({p["protocol"] for rule in dns for p in rule["ports"]}, {"TCP", "UDP"})
            self.assertEqual({p["port"] for rule in dns for p in rule["ports"]}, {53})
            outbound = self.find("NetworkPolicy", "https-and-identity", ns)["spec"]["egress"]
            self.assertEqual({p["port"] for rule in outbound for p in rule["ports"]}, {80, 443, 8080})
            internet = next(rule for rule in outbound if rule["ports"][0]["port"] == 443)
            self.assertEqual(set(internet["to"][0]["ipBlock"]["except"]), {"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"})
        gateway = self.find("NetworkPolicy", "gateway-ingress", "public")["spec"]
        self.assertEqual(gateway["podSelector"], {"matchLabels": {"app": "api"}})
        self.assertEqual({p["port"] for rule in gateway["ingress"] for p in rule["ports"]}, {8080})
        self.assertEqual({peer["ipBlock"]["cidr"] for rule in gateway["ingress"] for peer in rule["from"]}, {"35.191.0.0/16", "130.211.0.0/22"})

    def test_local_dns_and_workload_identity_ports_have_exact_link_local_targets(self):
        for ns in ["public", "cardano", "postgres"]:
            with self.subTest(namespace=ns):
                dns = self.find("NetworkPolicy", "dns", ns)["spec"]
                self.assertEqual(dns["policyTypes"], ["Egress"])
                self.assertEqual(dns["podSelector"], {})
                self.assertEqual(dns["egress"], [{"to": [{"namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": "kube-system"}}}, {"ipBlock": {"cidr": "169.254.20.10/32"}}, {"ipBlock": {"cidr": "169.254.169.254/32"}}], "ports": [{"protocol": "UDP", "port": 53}, {"protocol": "TCP", "port": 53}]}])
                identity = self.find("NetworkPolicy", "https-and-identity", ns)["spec"]
                self.assertEqual(identity["policyTypes"], ["Egress"])
                self.assertEqual(identity["egress"][1:], [{"to": [{"ipBlock": {"cidr": "169.254.169.254/32"}}], "ports": [{"protocol": "TCP", "port": 80}, {"protocol": "TCP", "port": 8080}]}])
                self.assertEqual(identity["egress"][0], {"to": [{"ipBlock": {"cidr": "0.0.0.0/0", "except": ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16"]}}], "ports": [{"protocol": "TCP", "port": 443}]})
                self.assertNotIn("ingress", dns)
                self.assertNotIn("ingress", identity)

    def test_barman_project_is_literal_explicit_and_uses_workload_identity(self):
        for project in ["ben-gcloud", "other-fixture-project"]:
            infra = resources.infrastructure(arguments(project=project))
            store = next(value for value in infra if value["kind"] == "ObjectStore")["spec"]
            self.assertEqual(store["instanceSidecarConfiguration"]["env"], [{"name": "GOOGLE_CLOUD_PROJECT", "value": project}])
            self.assertEqual(store["configuration"]["googleCredentials"], {"gkeEnvironment": True})
            for config in [value for value in infra if value["kind"] == "ConfigMap" and value["metadata"]["name"] == "backend-config"]:
                self.assertEqual(config["data"]["GOOGLE_CLOUD_PROJECT"], project)
            self.assertNotIn("GOOGLE_APPLICATION_CREDENTIALS", json.dumps(infra))

    def test_narrow_dns_identity_repair_selection_contains_only_six_policies_and_objectstore(self):
        selected = [value for value in self.infra if value["kind"] == "NetworkPolicy" and value["metadata"]["name"] in {"dns", "https-and-identity"} or value["kind"] == "ObjectStore" and value["metadata"]["name"] == "aggro-backups"]
        self.assertEqual(len(selected), 7)
        self.assertEqual({(value["metadata"]["namespace"], value["metadata"]["name"]) for value in selected if value["kind"] == "NetworkPolicy"}, {(ns, name) for ns in ["public", "cardano", "postgres"] for name in ["dns", "https-and-identity"]})
        self.assertEqual({value["kind"] for value in selected}, {"NetworkPolicy", "ObjectStore"})

    def test_gateway_https_exact_host_and_private_backend(self):
        gateway = self.find("Gateway", "api", "public")
        self.assertEqual(gateway["metadata"]["annotations"]["networking.gke.io/certmap"], "aggro-api")
        self.assertEqual(gateway["spec"]["listeners"], [{"name": "https", "protocol": "HTTPS", "port": 443, "hostname": "api.aggro.pro", "allowedRoutes": {"namespaces": {"from": "Same"}}}])
        route = self.find("HTTPRoute", "api", "public")["spec"]
        self.assertEqual(route["hostnames"], ["api.aggro.pro"])
        app = resources.applications(self.a)
        self.assertEqual(next(v for v in app if v["kind"] == "Service")["spec"]["type"], "ClusterIP")
        self.assertEqual(next(v for v in app if v["kind"] == "HealthCheckPolicy")["spec"]["default"]["config"]["httpHealthCheck"]["requestPath"], "/health/ready")

    def test_processes_use_immutable_image_and_hardened_security(self):
        for deployment in (v for v in resources.applications(self.a) if v["kind"] == "Deployment"):
            spec = deployment["spec"]["template"]["spec"]
            backend = spec["containers"][0]
            self.assertEqual(backend["image"], self.a.image)
            self.assertEqual(backend["securityContext"]["capabilities"], {"drop": ["ALL"]})
            self.assertTrue(backend["securityContext"]["readOnlyRootFilesystem"])
            self.assertFalse(backend["securityContext"]["allowPrivilegeEscalation"])
            self.assertEqual(backend["securityContext"]["runAsUser"], 65532)
            self.assertFalse(spec["automountServiceAccountToken"])

    def test_scoped_applications_and_config_restart_hash(self):
        api = resources.applications(self.a, "api")
        indexers = resources.applications(self.a, "indexers")
        self.assertEqual({v["metadata"]["namespace"] for v in api}, {"public"})
        self.assertEqual({v["metadata"]["namespace"] for v in indexers}, {"cardano"})
        before = api[0]["spec"]["template"]["metadata"]["annotations"]
        after = resources.applications(arguments(contract_release='{"network":"mainnet","version":"v2"}'), "api")[0]["spec"]["template"]["metadata"]["annotations"]
        self.assertNotEqual(before, after)

    def test_migration_job_uses_dedicated_role_and_direct_secret(self):
        job = resources.migration(self.a, "migrate-v0-1-0-123")
        self.assertEqual(job["metadata"]["namespace"], "postgres")
        self.assertEqual(job["spec"]["backoffLimit"], 0)
        self.assertEqual(job["spec"]["activeDeadlineSeconds"], 600)
        pod = job["spec"]["template"]["spec"]
        self.assertEqual(pod["serviceAccountName"], "migrator")
        self.assertFalse(pod["automountServiceAccountToken"])
        self.assertEqual(pod["containers"][0]["args"], ["migrate"])
        self.assertIn({"secretRef": {"name": "backend-migrator"}}, pod["containers"][0]["envFrom"])

    def test_recovery_reads_primary_archive_with_isolated_identity(self):
        original = copy.deepcopy(self.infra)
        recovered = resources.restore(self.a, "aggro-restore-123")
        spec = recovered["spec"]
        self.assertEqual(spec["bootstrap"], {"recovery": {"source": "primary-backup"}})
        self.assertEqual(spec["externalClusters"][0]["plugin"]["parameters"], {"barmanObjectName": "aggro-backups", "serverName": "aggro-pg"})
        self.assertNotIn("plugins", spec)
        self.assertNotIn("managed", spec)
        self.assertFalse(spec["enableSuperuserAccess"])
        self.assertEqual(spec["serviceAccountTemplate"]["metadata"]["annotations"]["iam.gke.io/gcp-service-account"], "aggro-pg-restore@ben-gcloud.iam.gserviceaccount.com")
        self.assertEqual(resources.infrastructure(self.a), original, "recovery must not mutate the primary definition")


    def test_holder_authorizer_is_private_pinned_and_separately_credentialed(self):
        a=arguments(contract_release=json.dumps({'serviceFeeVersion':'holder-v1'}))
        objects=resources.applications(a)
        authorizer=next(o for o in objects if o['kind']=='Deployment' and o['metadata']['name']=='fee-authorizer')
        pod=authorizer['spec']['template']['spec'];container=pod['containers'][0]
        self.assertEqual(pod['serviceAccountName'],'fee-authorizer')
        self.assertEqual(container['args'],['fee-authorizer'])
        self.assertEqual(container['image'],a.image)
        self.assertIn({'secretRef':{'name':'backend-fee-authorizer'}},container['envFrom'])
        self.assertIn({'name':'fee-authorizer-tls','secret':{'secretName':'fee-authorizer-tls','defaultMode':292}},pod['volumes'])
        api=resources.pod(a,'api','public');self.assertIn({'name':'fee-authorizer-ca','configMap':{'name':'fee-authorizer-ca'}},api['volumes'])
        self.assertNotIn('fee-authorizer-tls',json.dumps(api))
        svc=next(o for o in objects if o['kind']=='Service' and o['metadata']['name']=='fee-authorizer')
        self.assertEqual(svc['spec']['type'],'ClusterIP')
        self.assertFalse(any(o['metadata']['name']=='fee-authorizer' for o in resources.applications(arguments())))
        policy=next(o for o in self.infra if o['kind']=='NetworkPolicy' and o['metadata']['name']=='fee-authorizer-ingress')
        self.assertEqual(policy['spec']['ingress'][0]['from'][0]['podSelector']['matchLabels'],{'app':'api'})
        self.assertNotIn('fee-authorizer',json.dumps(next(o for o in self.infra if o['kind']=='HTTPRoute')))


class ConsoleManifestTests(unittest.TestCase):
    def setUp(self):
        self.a=arguments(console_host='console.aggro.pro',console_namespaces=resources.CONSOLE_DEFAULT_NAMESPACES,console_ogmios_cidrs='8.8.8.8/32',console_image='registry/admin-console@sha256:'+'c'*64)
        self.infra=resources.console_infrastructure(self.a)

    def test_explicit_console_scope_and_no_ordinary_activation(self):
        ordinary=resources.infrastructure(self.a)+resources.applications(self.a)
        self.assertNotIn('console', {o['metadata'].get('namespace') for o in ordinary})
        self.assertNotIn('console-https',json.dumps(ordinary))
        for value in ['', 'public,public', ',public', ','.join('namespace'+str(i) for i in range(9))]:
            with self.assertRaises(ValueError): resources.console_infrastructure(arguments(console_namespaces=value))
        self.assertNotIn('Secret',{o['kind'] for o in self.infra})
        cluster_role=next(o for o in self.infra if o['kind']=='ClusterRole')
        self.assertEqual(cluster_role['rules'],[{'apiGroups':[''],'resources':['nodes'],'verbs':['get','list']},{'apiGroups':['metrics.k8s.io'],'resources':['nodes'],'verbs':['get','list']}])
        binding=next(o for o in self.infra if o['kind']=='ClusterRoleBinding')
        self.assertEqual(binding['subjects'],[{'kind':'ServiceAccount','name':'admin-collector','namespace':'console'}])
        gateway=resources.console_gateway(self.a)
        listener=gateway['spec']['listeners'][0]
        self.assertEqual(listener['hostname'],'console.aggro.pro')
        self.assertEqual(listener['allowedRoutes']['namespaces']['from'],'Selector')

    def test_web_no_token_or_google_iam_collector_only_namespaced_reads(self):
        apps=resources.console_applications(self.a)
        for deployment in [o for o in apps if o['kind']=='Deployment']:
            name=deployment['metadata']['name'];pod=deployment['spec']['template']['spec'];container=pod['containers'][0]
            self.assertEqual(pod['automountServiceAccountToken'],name=='admin-collector')
            self.assertEqual(container['image'],self.a.console_image)
            self.assertEqual(container['args'],[name])
            self.assertEqual(container['resources']['requests'],{'cpu':'250m','memory':'512Mi'})
            self.assertTrue(container['securityContext']['readOnlyRootFilesystem'])
            self.assertEqual(container['envFrom'],[{'configMapRef':{'name':'console-config'}},{'secretRef':{'name':'backend-'+name}}])
        self.assertNotIn('iam.gke.io',json.dumps(self.infra))
        for role in [o for o in self.infra if o['kind']=='Role']:
            self.assertIn(role['metadata']['namespace'],resources.CONSOLE_DEFAULT_NAMESPACES.split(','))
            for rule in role['rules']:
                self.assertEqual(rule['verbs'],['get','list'])
                self.assertFalse(set(rule['resources']) & {'secrets','pods/log','pods/exec','nodes','nodes/proxy'})
        for binding in [o for o in self.infra if o['kind']=='RoleBinding']:
            self.assertEqual(binding['subjects'],[{'kind':'ServiceAccount','name':'admin-collector','namespace':'console'}])

    def test_network_default_deny_and_no_web_provider_or_metadata_path(self):
        policies=[o for o in self.infra if o['kind']=='NetworkPolicy' and o['metadata']['namespace']=='console']
        deny=next(o for o in policies if o['metadata']['name']=='default-deny')
        self.assertEqual(deny['spec'],{'podSelector':{},'policyTypes':['Ingress','Egress']})
        for policy in policies:
            spec=policy['spec']
            if 'egress' in spec:
                ports={p['port'] for rule in spec['egress'] for p in rule['ports']}
                if ports & {443,9187}: self.assertEqual(spec['podSelector'],{'matchLabels':{'app':'admin-collector'}})
        self.assertNotIn('169.254.169.254',json.dumps(policies))
        self.assertNotIn('0.0.0.0/0',json.dumps(policies))
        self.assertFalse(any(o['kind']=='Service' and o['metadata']['name']=='admin-collector' for o in resources.console_applications(self.a)))
        for invalid in ['0.0.0.0/0','10.0.0.0/8','169.254.169.254/32','::/0']:
            with self.assertRaises(ValueError): resources.console_infrastructure(arguments(console_ogmios_cidrs=invalid))

    def test_console_config_is_minimal_and_origin_is_stored(self):
        config=next(o['data'] for o in self.infra if o['kind']=='ConfigMap')
        self.assertEqual(config['CONSOLE_ORIGIN'],'https://console.aggro.pro')
        self.assertEqual(config['CONSOLE_DEV_LOOPBACK'],'false')
        self.assertEqual(config['CONSOLE_ASSET_DIR'],'/app/console')
        self.assertFalse(set(config) & {'OGMIOS_URL','KUPO_URL','GOOGLE_CLOUD_PROJECT','MEDIA_BUCKET'})

    def test_ogmios_rejects_special_use_ranges_and_containing_supernets(self):
        forbidden=[
            '0.0.0.0/0', '0.0.0.0/0.0.0.0', '0.0.0.0/8', '0.0.0.0/32',
            '10.0.0.0/8', '100.64.0.0/10', '127.0.0.0/8',
            '169.254.0.0/16', '169.254.169.254/32', '172.16.0.0/12',
            '192.0.0.0/24', '192.0.0.9/32', '192.0.2.0/24',
            '192.88.99.0/24', '192.168.0.0/16', '198.18.0.0/15',
            '198.51.100.0/24', '203.0.113.0/24', '224.0.0.0/4',
            '233.252.0.0/24', '240.0.0.0/4', '255.255.255.255/32',
            # Public endpoints do not imply that the whole network is public.
            '8.0.0.0/6', '100.0.0.0/8', '128.0.0.0/1', '192.0.0.0/8',
            '224.0.0.0/3', '8.0.0.0/252.0.0.0', '8.0.0.0/3.255.255.255',
        ]
        for cidr in forbidden:
            for value in [cidr, '8.8.8.8/32,'+cidr, cidr+',8.8.8.8/32']:
                with self.subTest(cidrs=value), self.assertRaises(ValueError):
                    resources.console_infrastructure(arguments(console_ogmios_cidrs=value))

    def test_ogmios_preserves_public_provider_routes_and_canonical_peers(self):
        cases=[
            # Retained v0.2.5 provider policy destinations, not a live DNS probe.
            ('104.26.6.189/32,104.26.7.189/32,172.67.74.180/32',
             ['104.26.6.189/32','104.26.7.189/32','172.67.74.180/32']),
            ('104.16.0.0/13,8.8.8.0/24', ['104.16.0.0/13','8.8.8.0/24']),
            ('8.8.8.8', ['8.8.8.8/32']),
            ('8.8.8.0/255.255.255.0,1.1.1.0/0.0.0.255', ['8.8.8.0/24','1.1.1.0/24']),
        ]
        for value,expected in cases:
            with self.subTest(cidrs=value):
                infra=resources.console_infrastructure(arguments(console_ogmios_cidrs=value))
                policy=next(o for o in infra if o['kind']=='NetworkPolicy' and o['metadata']['name']=='collector-ogmios')
                self.assertEqual(policy['spec'],{
                    'podSelector':{'matchLabels':{'app':'admin-collector'}}, 'policyTypes':['Egress'],
                    'egress':[{'to':[{'ipBlock':{'cidr':cidr}} for cidr in expected],
                               'ports':[{'protocol':'TCP','port':443}]}],
                })

    def test_ogmios_rejects_malformed_or_ipv6_entries_and_preserves_empty_default(self):
        for value in ['::/0','2606:4700::/32','::ffff:8.8.8.8/128','8.8.8.1/24',
                      '8.8.8.8/33','08.8.8.8/32','not-a-cidr',',8.8.8.8/32',
                      '8.8.8.8/32,','8.8.8.8/32,,1.1.1.1/32',' 8.8.8.8/32']:
            with self.subTest(cidrs=value), self.assertRaises(ValueError):
                resources.console_infrastructure(arguments(console_ogmios_cidrs=value))
        for a in [arguments(),arguments(console_ogmios_cidrs='')]:
            infra=resources.console_infrastructure(a)
            self.assertNotIn('collector-ogmios',{o['metadata']['name'] for o in infra})


    def test_console_migrator_does_not_inherit_contract_or_provider_config(self):
        a=arguments(console_migration=True,contract_release='{"serviceFeeVersion":"holder-v1"}')
        pod=resources.migration(a,'console-migrate-test')['spec']['template']['spec']
        container=pod['containers'][0]
        self.assertEqual(container['envFrom'],[{'secretRef':{'name':'backend-migrator'}}])
        self.assertEqual({v['name'] for v in container['env']},{'NETWORK','DATABASE_SSL_CA_FILE','DATABASE_SSL_SERVERNAME'})
        self.assertEqual(pod['volumes'],[{'name':'db-ca','configMap':{'name':'database-ca'}}])
        self.assertNotIn('contract-release',json.dumps(pod))


if __name__ == "__main__":
    unittest.main()
