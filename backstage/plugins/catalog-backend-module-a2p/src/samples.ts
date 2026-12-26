import type { Capacity } from './entities';

// For the tests: one Capacity of each kind, as a2p answers them. provider.test.ts sends them, so the schema accepts them.

export const SOURCE = 'https://a2p.example.com/catalog/v1/capacities';

const alice = { id: 'agt-0123456789abcdef0123456789abcdef', name: 'alice' };
const bob = { id: 'agt-fedcba9876543210fedcba9876543210', name: 'bob' };

const sample = (id: string, provisioner: string, parameters: Capacity['parameters'], port?: number): Capacity => {
  const [kind, name] = id.split('.');
  return {
    id,
    kind,
    name,
    owner: alice,
    provisioner,
    parameters,
    phase: 'ready',
    reason: 'observed',
    observed_at: '2026-12-26T10:00:00Z',
    on_main: true,
    ...(port && { connection: { host: `${kind}.a2p-${kind}-${name}.svc`, port } }),
    depends_on: [],
  };
};

export const attachment: Capacity = {
  ...sample('attachment.team-a-cache', 'argocd', { service: 'redis.orders', namespace: 'team-a', alias: 'cache', rotation: 1 }),
  connection: {
    secret: { namespace: 'a2p-ns-team-a', name: 'a2p-att-cache', keys: ['host', 'port', 'username', 'password', 'url', 'rotation'] },
  },
  depends_on: ['redis.orders', 'namespace.team-a'],
  merge_request: 'https://gitlab.example/root/a2p/-/merge_requests/3',
};

export const capacities: Capacity[] = [
  attachment,
  sample('namespace.team-a', 'terraform', { cpu_millicores: 500, memory_mib: 512, pods: 5 }),
  sample('gitlab-group.team-a', 'crossplane', { description: 'The code of team-a' }),
  sample('cache.sessions', 'argocd', { memory_mib: 64 }),
  sample('redis.orders', 'argocd', { plan: 'small' }, 6379),
  sample('postgresql.orders', 'argocd', { plan: 'small' }, 5432),
  sample('mysql.orders', 'argocd', { plan: 'medium' }, 3306),
  sample('rabbitmq.orders', 'argocd', { plan: 'small' }, 5672),
  { ...sample('kafka.orders', 'argocd', { plan: 'small' }, 9092), owner: bob },
];
