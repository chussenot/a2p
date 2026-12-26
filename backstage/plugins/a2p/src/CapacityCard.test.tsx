import type { Entity } from '@backstage/catalog-model';
import { renderTestApp } from '@backstage/frontend-test-utils';
import { catalogApiRef } from '@backstage/plugin-catalog-react';
import { catalogApiMock, createTestEntityPage } from '@backstage/plugin-catalog-react/testUtils';
import { act, screen, within } from '@testing-library/react';
import a2pPlugin from '.';

const NOW = Date.parse('2026-12-26T10:00:00Z');
const minutesAgo = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString();

function resource(id: string, annotations: Record<string, string>, relations: Record<string, string[]> = {}): Entity {
  return {
    apiVersion: 'backstage.io/v1alpha1',
    kind: 'Resource',
    metadata: {
      name: id,
      namespace: 'a2p',
      annotations: Object.fromEntries(
        Object.entries({ phase: 'ready', reason: 'observed', 'observed-at': minutesAgo(1), provisioner: 'argocd', ...annotations }).map(
          ([name, value]) => [`a2p.chussenot.github.io/${name}`, value],
        ),
      ),
    },
    spec: { type: id.split('.')[0], owner: 'group:a2p/agt-0123456789abcdef0123456789abcdef' },
    relations: Object.entries(relations).flatMap(([type, ids]) => ids.map(to => ({ type, targetRef: `resource:a2p/${to}` }))),
  };
}

const redis = resource(
  'redis.orders',
  { plan: 'small', host: 'redis.a2p-redis-orders.svc', port: '6379' },
  { dependencyOf: ['attachment.team-a-cache'] },
);
const attachment = resource(
  'attachment.team-a-cache',
  {
    'secret-namespace': 'a2p-ns-team-a',
    'secret-name': 'a2p-att-cache',
    'secret-keys': 'host,port,username,password,url,rotation',
    'merge-request': 'https://gitlab.example/root/a2p/-/merge_requests/3',
  },
  { dependsOn: ['redis.orders', 'namespace.team-a'] },
);
const namespace = resource('namespace.team-a', { provisioner: 'terraform' }, { dependencyOf: ['attachment.team-a-cache'] });
const component = (name: string): Entity => ({
  apiVersion: 'backstage.io/v1alpha1',
  kind: 'Component',
  metadata: { name: 'orders', annotations: { 'a2p.chussenot.github.io/namespace': name } },
  spec: { type: 'service', lifecycle: 'production', owner: 'guests' },
});

/** The page of an entity, with the plugin as an app installs it and what the catalog of Backstage has. */
async function open(entity: Entity, entities: Entity[]) {
  const catalog = catalogApiMock({ entities });
  const calls = ['getEntitiesByRefs', 'getEntityByRef'].map(name => jest.spyOn(catalog, name as 'getEntityByRef'));
  renderTestApp({ features: [a2pPlugin], extensions: [createTestEntityPage({ entity })], apis: [[catalogApiRef, catalog]] });
  await screen.findByRole('table');
  return { calls: () => calls.reduce((sum, call) => sum + call.mock.calls.length, 0) };
}
const row = (title: string) => screen.queryByRole('cell', { name: title })?.closest('tr') ?? null;

/** Links only: nothing to press, to fill or to send. */
function expectNoControl() {
  const card = screen.getByRole('table').parentElement!.parentElement!;
  expect(card.querySelectorAll('button, input, select, textarea, form, [role=button], [contenteditable]')).toHaveLength(0);
  expect(within(card).getAllByRole('link').length).toBeGreaterThan(0);
}

beforeEach(() => jest.useFakeTimers({ now: NOW, advanceTimers: true }));
afterEach(() => jest.useRealTimers());

it('shows an attachment, with the Secret to read and what it depends on', async () => {
  await open(attachment, [attachment, redis, namespace]);
  expect(row('Kind')).toHaveTextContent('attachment');
  expect(row('Plan')).toBeNull();
  expect(row('Phase')).toHaveTextContent('ready (observed), observed 1 min ago');
  expect(row('Owner')).toHaveTextContent('agt-0123456789abcdef0123456789abcdef');
  expect(row('Provisioner')).toHaveTextContent('argocd');
  expect(row('Address')).toBeNull();
  expect(row('Secret')).toHaveTextContent('a2p-att-cache in the namespace a2p-ns-team-a');
  expect(row('Keys of the Secret')).toHaveTextContent('host, port, username, password, url, rotation');
  expect(within(row('Depends on')!).getByRole('link', { name: 'redis.orders' })).toBeInTheDocument();
  expect(within(row('Depends on')!).getByRole('link', { name: 'namespace.team-a' })).toBeInTheDocument();
  expect(row('Used by')).toBeNull();
  expect(within(row('Merge request')!).getByRole('link')).toHaveAttribute('href', 'https://gitlab.example/root/a2p/-/merge_requests/3');
  expect(screen.queryByText(/stale|not found/)).toBeNull();
  expectNoControl();
});

it('shows a service, with its plan, its address and what depends on it', async () => {
  await open(redis, [attachment, redis, namespace]);
  expect(row('Plan')).toHaveTextContent('small');
  expect(row('Address')).toHaveTextContent('redis.a2p-redis-orders.svc:6379');
  expect(row('Secret')).toBeNull();
  expect(within(row('Used by')!).getByRole('link', { name: 'attachment.team-a-cache' })).toBeInTheDocument();
  expect(row('Depends on')).toBeNull();
  expect(row('Merge request')).toBeNull();
  expectNoControl();
});

it.each([
  ['ready', minutesAgo(2.9), 'status-ok', 'ready (observed), observed 2 min ago'],
  ['ready', minutesAgo(3.1), 'status-warning', 'ready (observed), stale, observed 3 min ago'],
  ['ready', minutesAgo(180), 'status-warning', 'ready (observed), stale, observed 3 h ago'],
  ['unknown', minutesAgo(0), 'status-warning', 'unknown (observed), stale, observed less than a minute ago'],
  ['ready', minutesAgo(-0.9), 'status-ok', 'ready (observed), observed less than a minute ago'],
  ['ready', minutesAgo(-1.1), 'status-warning', 'ready (observed), stale, observed less than a minute ago'],
  ['failed', minutesAgo(1), 'status-error', 'failed (observed), observed 1 min ago'],
  ['rejected', minutesAgo(1), 'status-error', 'rejected (observed), observed 1 min ago'],
  ['degraded', minutesAgo(1), 'status-error', 'degraded (observed), observed 1 min ago'],
  ['drifted', minutesAgo(1), 'status-error', 'drifted (observed), observed 1 min ago'],
  ['provisioning', minutesAgo(1), 'status-pending', 'provisioning (observed), observed 1 min ago'],
])('shows %s, observed at %s, with %s', async (phase, observedAt, icon, text) => {
  await open(resource('redis.x', { phase, 'observed-at': observedAt }), []);
  expect(row('Phase')).toHaveTextContent(text);
  expect(within(row('Phase')!).getByTestId(icon)).toBeInTheDocument();
});

it('shows a Capacity that nobody has observed as stale', async () => {
  const entity = resource('redis.x', { phase: 'unknown', reason: 'not_observed' });
  delete entity.metadata.annotations!['a2p.chussenot.github.io/observed-at'];
  await open(entity, []);
  expect(row('Phase')).toHaveTextContent('unknown (not_observed), stale, never observed');
});

it('shows a Resource that a file registered with a short name of its owner', async () => {
  const entity = resource('redis.x', {});
  await open({ ...entity, spec: { ...entity.spec, owner: 'guests' } }, []);
  expect(within(row('Owner')!).getByRole('link', { name: 'guests' })).toBeInTheDocument();
});

it('shows a dependency that Backstage does not have as text', async () => {
  await open(attachment, [attachment, namespace]);
  expect(row('Depends on')).toHaveTextContent('redis.orders (not found)');
  expect(within(row('Depends on')!).queryByRole('link', { name: 'redis.orders' })).toBeNull();
  expect(within(row('Depends on')!).getByRole('link', { name: 'namespace.team-a' })).toBeInTheDocument();
});

it('does not read or count again while the page stays open', async () => {
  const { calls } = await open(attachment, [attachment, redis, namespace]);
  const before = calls();
  expect(before).toBeGreaterThan(0);
  await act(async () => jest.advanceTimersByTime(60 * 60_000));
  expect(row('Phase')).toHaveTextContent('ready (observed), observed 1 min ago');
  expect(calls()).toBe(before);
});

it('shows on a Component its namespace, and what is attached to it with its service', async () => {
  const other = resource('attachment.team-b-cache', {}, { dependsOn: ['redis.orders', 'namespace.team-b'] });
  const stale = resource('redis.orders', { 'observed-at': minutesAgo(10) });
  await open(component('team-a'), [attachment, stale, namespace, other]);
  expect(row('Namespace')).toHaveTextContent('namespace.team-a ready (observed), observed 1 min ago');
  expect(row('Attachments')).toHaveTextContent(
    'attachment.team-a-cache ready (observed), observed 1 min agoredis.orders ready (observed), stale, observed 10 min ago',
  );
  expect(within(row('Attachments')!).getAllByRole('link').map(link => link.textContent)).toEqual(['attachment.team-a-cache', 'redis.orders']);
  expectNoControl();
});

it('finds the namespace of a Component whatever the case of its annotation', async () => {
  await open(component('Team-A'), [attachment, redis, namespace]);
  expect(within(row('Attachments')!).getAllByRole('link').map(link => link.textContent)).toEqual(['attachment.team-a-cache', 'redis.orders']);
});

it('shows among the attachments of a namespace nothing else that depends on it', async () => {
  const other = resource('cache.x', {}, { dependsOn: ['namespace.team-a'] });
  const both = { ...namespace, relations: [...namespace.relations!, { type: 'dependencyOf', targetRef: 'resource:a2p/cache.x' }] };
  await open(component('team-a'), [attachment, redis, both, other]);
  expect(within(row('Attachments')!).queryByRole('link', { name: 'cache.x' })).toBeNull();
});

it('shows a namespace without attachments', async () => {
  await open(component('team-b'), [resource('namespace.team-b', {})]);
  expect(row('Attachments')).toHaveTextContent('none');
});

it.each(['team-z', '../team a'])('says that the namespace %s was not found, when no Capacity has that name', async name => {
  await open(component(name), [attachment, redis, namespace]);
  expect(row('Namespace')).toHaveTextContent(`namespace.${name} (not found)`);
  expect(row('Attachments')).toBeNull();
});

it.each([
  ['a Resource that is not of a2p', { ...redis, metadata: { name: 'bucket' } }],
  ['a Resource of another source that looks like one of a2p', { ...redis, metadata: { ...redis.metadata, namespace: 'default' } }],
  ['a Component without the annotation', { ...component('team-a'), metadata: { name: 'orders' } }],
])('has no card on %s', async (_case, entity) => {
  renderTestApp({ features: [a2pPlugin], extensions: [createTestEntityPage({ entity })] });
  expect(await screen.findByTestId('empty-entity-page')).toBeInTheDocument();
});
