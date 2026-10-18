"""Validated, persistent resource inputs for the four ancillary operators."""
import copy
import json
import re
from decimal import Decimal
from pathlib import Path


BASELINE_PATH = Path(__file__).resolve().parents[1] / 'operator-resources/baseline.json'
DEFAULT_PATH = Path(__file__).resolve().parents[1] / 'operator-resources/production.json'
COMPONENTS = ('certManagerController', 'certManagerCainjector', 'certManagerWebhook', 'barmanCloud')
RESOURCE_KEYS = {'cpu', 'memory', 'ephemeral-storage'}


def quantity(value, resource):
    """Compare an intentionally small, explicit subset of Kubernetes quantities."""
    if not isinstance(value, str) or len(value) > 32:
        raise ValueError('Resource quantities must be positive strings')
    if resource == 'cpu':
        match = re.fullmatch(r'([0-9]+(?:\.[0-9]+)?)(m?)', value)
        if not match or (match[2] and '.' in match[1]):
            raise ValueError('CPU must use decimal cores or integer millicores')
        amount = Decimal(match[1]) / (1000 if match[2] else 1)
        if amount * 1000 != (amount * 1000).to_integral_value():
            raise ValueError('CPU precision must be at least one millicore')
    else:
        match = re.fullmatch(r'([0-9]+(?:\.[0-9]+)?)(Ki|Mi|Gi|Ti|K|M|G|T)?', value)
        if not match:
            raise ValueError('Memory/storage must use bytes or Ki/Mi/Gi/Ti/K/M/G/T units')
        unit = match[2] or ''
        exponent = {'': 0, 'K': 1, 'M': 2, 'G': 3, 'T': 4}.get(unit.rstrip('i'))
        amount = Decimal(match[1]) * (1024 if unit.endswith('i') else 1000) ** exponent
    if amount <= 0:
        raise ValueError('Resource quantities must be positive')
    return amount


def validate_profile(profile):
    if not isinstance(profile, dict) or set(profile) != {'version', 'name', 'resources'}:
        raise ValueError('Operator resource profile requires version, name and resources only')
    if type(profile['version']) is not int or profile['version'] != 1:
        raise ValueError('Unsupported operator resource profile version')
    if not isinstance(profile['name'], str) or not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,62}', profile['name']):
        raise ValueError('Operator resource profile name must be a lowercase identifier')
    components = profile['resources']
    if not isinstance(components, dict) or set(components) != set(COMPONENTS):
        raise ValueError('Operator resource profile must specify all four components exactly')
    for component, resources in components.items():
        if not isinstance(resources, dict) or set(resources) not in ({'requests'}, {'requests', 'limits'}):
            raise ValueError(component + ' requires requests and optional limits only')
        requests = resources['requests']
        if not isinstance(requests, dict) or set(requests) != RESOURCE_KEYS:
            raise ValueError(component + ' requires CPU, memory and ephemeral-storage requests')
        requested = {key: quantity(value, key) for key, value in requests.items()}
        if 'limits' in resources:
            limits = resources['limits']
            if not isinstance(limits, dict) or not limits or set(limits) - RESOURCE_KEYS:
                raise ValueError(component + ' limits must contain supported resources')
            for key, value in limits.items():
                limited = quantity(value, key)
                if limited < requested[key]:
                    raise ValueError(component + ' limit must be at least its request: ' + key)
                if key == 'ephemeral-storage' and limited != requested[key]:
                    raise ValueError(component + ' ephemeral-storage limit must equal its request on Autopilot')
    return copy.deepcopy(profile)


def unique_object(pairs):
    value = {}
    for key, item in pairs:
        if key in value:
            raise ValueError('Duplicate operator resource profile key: ' + key)
        value[key] = item
    return value


def load_profile(path=None):
    selected = DEFAULT_PATH if path is None else Path(path)
    try:
        profile = json.loads(selected.read_text(), object_pairs_hook=unique_object)
    except (OSError, json.JSONDecodeError) as error:
        raise ValueError('Cannot read operator resource profile: ' + str(selected)) from error
    return validate_profile(profile)


def helm_values(profile):
    profile = validate_profile(profile)
    resources = profile['resources']
    return {'resources': resources['certManagerController'],
            'cainjector': {'resources': resources['certManagerCainjector']},
            'webhook': {'resources': resources['certManagerWebhook']}}


def parse_manifest(source):
    """kubectl local patch prints one JSON object per YAML document."""
    decoder = json.JSONDecoder()
    items = []
    remaining = source.lstrip()
    while remaining:
        try:
            item, end = decoder.raw_decode(remaining)
        except json.JSONDecodeError as error:
            raise ValueError('Cannot parse client-rendered Barman manifest') from error
        if not isinstance(item, dict):
            raise ValueError('Barman manifest documents must be objects')
        items.append(item)
        remaining = remaining[end:].lstrip()
    if len(items) == 1 and items[0].get('kind') == 'List':
        return items[0]
    return {'apiVersion': 'v1', 'kind': 'List', 'items': items}


def barman_manifest(manifest, profile):
    """Transform the pinned client-rendered manifest before its single apply."""
    profile = validate_profile(profile)
    if not isinstance(manifest, dict) or manifest.get('kind') != 'List' or not isinstance(manifest.get('items'), list):
        raise ValueError('Barman manifest must be a Kubernetes List')
    manifest = copy.deepcopy(manifest)
    matches = [item for item in manifest['items'] if isinstance(item, dict) and
               item.get('kind') == 'Deployment' and item.get('metadata', {}).get('name') == 'barman-cloud' and
               item.get('metadata', {}).get('namespace') == 'cnpg-system']
    if len(matches) != 1:
        raise ValueError('Expected exactly one cnpg-system/barman-cloud Deployment')
    containers = matches[0].get('spec', {}).get('template', {}).get('spec', {}).get('containers')
    if not isinstance(containers, list) or len(containers) != 1 or not isinstance(containers[0], dict) or containers[0].get('name') != 'barman-cloud':
        raise ValueError('Expected the pinned Barman barman-cloud container only')
    containers[0]['resources'] = profile['resources']['barmanCloud']
    return manifest


def barman_resource_patch(deployment, profile):
    """Replace only resources, including limits omitted from the selected profile.

    Server-side apply cannot delete omitted fields owned by another manager.
    JSON Patch replaces the complete resource block without changing other
    container settings. Identity/version tests make any intervening write fail.
    """
    desired = validate_profile(profile)['resources']['barmanCloud']
    if not isinstance(deployment, dict):
        raise ValueError('Expected the live cnpg-system/barman-cloud Deployment')
    metadata = deployment.get('metadata', {})
    if (not isinstance(metadata, dict) or deployment.get('kind') != 'Deployment' or metadata.get('name') != 'barman-cloud'
            or metadata.get('namespace') != 'cnpg-system'
            or any(not isinstance(metadata.get(field), str) or not metadata[field].strip()
                   for field in ('uid', 'resourceVersion'))):
        raise ValueError('Expected the live cnpg-system/barman-cloud Deployment with UID and resourceVersion')
    containers = deployment.get('spec', {}).get('template', {}).get('spec', {}).get('containers')
    if (not isinstance(containers, list) or len(containers) != 1
            or not isinstance(containers[0], dict) or containers[0].get('name') != 'barman-cloud'):
        raise ValueError('Expected the pinned Barman barman-cloud container only')
    if containers[0].get('resources') == desired:
        return []
    return [{'op': 'test', 'path': '/metadata/uid', 'value': metadata['uid']},
            {'op': 'test', 'path': '/metadata/resourceVersion', 'value': metadata['resourceVersion']},
            {'op': 'test', 'path': '/spec/template/spec/containers/0/name', 'value': 'barman-cloud'},
            {'op': 'add', 'path': '/spec/template/spec/containers/0/resources', 'value': desired}]
