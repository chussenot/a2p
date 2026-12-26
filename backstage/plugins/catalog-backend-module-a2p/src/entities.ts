import type { Entity } from '@backstage/catalog-model';

/** A Capacity as `GET /catalog/v1/capacities` gives it (catalog.json, which every answer is validated against). */
export interface Capacity {
  id: string;
  kind: string;
  name: string;
  owner: { id: string; name: string };
  provisioner: string;
  parameters: Record<string, string | number>;
  phase: string;
  reason: string;
  observed_at?: string;
  on_main: boolean;
  connection?: { host: string; port: number } | { secret: { namespace: string; name: string; keys: string[] } };
  depends_on: string[];
  merge_request?: string;
}

/** The entities of Backstage for all the Capacities of a2p, read from the address `source`. */
export function entitiesOf(capacities: Capacity[], source: string): Entity[] {
  const origin = {
    'backstage.io/managed-by-location': `url:${source}`,
    'backstage.io/managed-by-origin-location': `url:${source}`,
  };
  const owners = new Map(capacities.map(c => [c.owner.id, c.owner.name]));
  return [
    ...[...owners].map(([id, name]) => ({
      apiVersion: 'backstage.io/v1alpha1',
      kind: 'Group',
      metadata: { name: id, namespace: 'a2p', annotations: origin },
      spec: { type: 'agent', profile: { displayName: name }, children: [] },
    })),
    ...capacities.map(c => ({
      apiVersion: 'backstage.io/v1alpha1',
      kind: 'Resource',
      metadata: {
        name: c.id,
        annotations: { ...origin, ...annotationsOf(c) },
        ...(c.merge_request && { links: [{ url: c.merge_request, title: 'Merge request' }] }),
      },
      spec: {
        type: c.kind,
        owner: `group:a2p/${c.owner.id}`,
        dependsOn: c.depends_on.map(id => `resource:default/${id}`),
      },
    })),
  ];
}

function annotationsOf(c: Capacity): Record<string, string> {
  const at = c.connection;
  const values = {
    phase: c.phase,
    reason: c.reason,
    'observed-at': c.observed_at,
    provisioner: c.provisioner,
    plan: c.parameters.plan,
    'merge-request': c.merge_request,
    'on-main': c.on_main,
    ...(at && 'host' in at && { host: at.host, port: at.port }),
    ...(at && 'secret' in at && {
      'secret-namespace': at.secret.namespace,
      'secret-name': at.secret.name,
      'secret-keys': at.secret.keys.join(','),
    }),
  };
  return Object.fromEntries(
    Object.entries(values)
      .filter(([, value]) => value !== undefined)
      .map(([name, value]) => [`a2p.chussenot.github.io/${name}`, String(value)]),
  );
}
