import {
  EntityPolicies,
  FieldFormatEntityPolicy,
  groupEntityV1alpha1Validator,
  NoForeignRootFieldsEntityPolicy,
  resourceEntityV1alpha1Validator,
  SchemaValidEntityPolicy,
} from '@backstage/catalog-model';
import { entitiesOf } from './entities';
import { attachment, capacities, SOURCE } from './samples';

const entities = entitiesOf(capacities, SOURCE);
const named = (name: string) => entities.find(e => e.metadata.name === name)!;

it('gives an attachment with its owner, what it depends on and its Secret, by name only', () => {
  expect(named('attachment.team-a-cache')).toEqual({
    apiVersion: 'backstage.io/v1alpha1',
    kind: 'Resource',
    metadata: {
      name: 'attachment.team-a-cache',
      namespace: 'a2p',
      annotations: {
        'backstage.io/managed-by-location': `url:${SOURCE}`,
        'backstage.io/managed-by-origin-location': `url:${SOURCE}`,
        'a2p.chussenot.github.io/phase': 'ready',
        'a2p.chussenot.github.io/reason': 'observed',
        'a2p.chussenot.github.io/observed-at': '2026-12-26T10:00:00Z',
        'a2p.chussenot.github.io/provisioner': 'argocd',
        'a2p.chussenot.github.io/merge-request': 'https://gitlab.example/root/a2p/-/merge_requests/3',
        'a2p.chussenot.github.io/on-main': 'true',
        'a2p.chussenot.github.io/secret-namespace': 'a2p-ns-team-a',
        'a2p.chussenot.github.io/secret-name': 'a2p-att-cache',
        'a2p.chussenot.github.io/secret-keys': 'host,port,username,password,url,rotation',
      },
      links: [{ url: 'https://gitlab.example/root/a2p/-/merge_requests/3', title: 'Merge request' }],
    },
    spec: {
      type: 'attachment',
      owner: 'group:a2p/agt-0123456789abcdef0123456789abcdef',
      dependsOn: ['resource:a2p/redis.orders', 'resource:a2p/namespace.team-a'],
    },
  });
});

// The annotations beside phase, reason, observed-at and on-main, which every sample has with the same values.
it.each([
  ['namespace.team-a', { provisioner: 'terraform' }],
  ['gitlab-group.team-a', { provisioner: 'crossplane' }],
  ['cache.sessions', { provisioner: 'argocd' }],
  ['redis.orders', { provisioner: 'argocd', plan: 'small', host: 'redis.a2p-redis-orders.svc', port: '6379' }],
  ['postgresql.orders', { provisioner: 'argocd', plan: 'small', host: 'postgresql.a2p-postgresql-orders.svc', port: '5432' }],
  ['mysql.orders', { provisioner: 'argocd', plan: 'medium', host: 'mysql.a2p-mysql-orders.svc', port: '3306' }],
  ['rabbitmq.orders', { provisioner: 'argocd', plan: 'small', host: 'rabbitmq.a2p-rabbitmq-orders.svc', port: '5672' }],
  ['kafka.orders', { provisioner: 'argocd', plan: 'small', host: 'kafka.a2p-kafka-orders.svc', port: '9092' }],
])('gives %s the annotations of its kind', (name, expected) => {
  const own = Object.entries(named(name).metadata.annotations!)
    .filter(([key]) => key.startsWith('a2p.chussenot.github.io/'))
    .map(([key, value]) => [key.replace('a2p.chussenot.github.io/', ''), value]);
  expect(Object.fromEntries(own)).toEqual({
    phase: 'ready',
    reason: 'observed',
    'observed-at': '2026-12-26T10:00:00Z',
    'on-main': 'true',
    ...expected,
  });
  expect(named(name).spec).toMatchObject({ type: name.split('.')[0], dependsOn: [] });
  expect(named(name).metadata.links).toBeUndefined();
});

it('leaves out what an unobserved Capacity does not have', () => {
  const { observed_at: _, merge_request: __, connection: ___, ...rest } = attachment;
  const [, resource] = entitiesOf([{ ...rest, phase: 'unknown', reason: 'not_observed', on_main: false }], SOURCE);
  const names = Object.keys(resource.metadata.annotations!).filter(name => name.startsWith('a2p.'));
  expect(names.map(name => name.split('/')[1])).toEqual(['phase', 'reason', 'provisioner', 'on-main']);
  expect(resource.metadata.annotations!['a2p.chussenot.github.io/on-main']).toBe('false');
});

it('leaves out an address of a merge request that is none of the web', () => {
  const [, resource] = entitiesOf([{ ...attachment, merge_request: 'data:text/html,no' }], SOURCE);
  expect(resource.metadata.links).toBeUndefined();
  expect(JSON.stringify(resource)).not.toContain('data:');
});

it('gives one Group for each agent, with its name as display name', () => {
  expect(entities.filter(e => e.kind === 'Group').map(e => [e.metadata.namespace, e.metadata.name, e.spec])).toEqual([
    ['a2p', 'agt-0123456789abcdef0123456789abcdef', { type: 'agent', profile: { displayName: 'alice' }, children: [] }],
    ['a2p', 'agt-fedcba9876543210fedcba9876543210', { type: 'agent', profile: { displayName: 'bob' }, children: [] }],
  ]);
});

it('gives entities that Backstage accepts', async () => {
  const policy = EntityPolicies.allOf([
    new SchemaValidEntityPolicy(),
    new NoForeignRootFieldsEntityPolicy(),
    new FieldFormatEntityPolicy(),
  ]);
  for (const entity of entities) {
    await expect(policy.enforce(entity)).resolves.toBeDefined();
    const validator = entity.kind === 'Group' ? groupEntityV1alpha1Validator : resourceEntityV1alpha1Validator;
    await expect(validator.check(entity)).resolves.toBe(true);
  }
});
