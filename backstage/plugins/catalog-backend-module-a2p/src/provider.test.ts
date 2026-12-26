import type { SchedulerServiceTaskFunction, SchedulerServiceTaskScheduleDefinition } from '@backstage/backend-plugin-api';
import { mockServices, startTestBackend } from '@backstage/backend-test-utils';
import { catalogProcessingExtensionPoint, type EntityProvider } from '@backstage/plugin-catalog-node';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer as createHttpServer, type RequestListener } from 'node:http';
import { createServer, type Server } from 'node:https';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import tls from 'node:tls';
import a2pModule from '.';
import { capacities } from './samples';

const TOKEN = 'a2pr_of-the-tests';
const dir = mkdtempSync(join(tmpdir(), 'a2p-backstage-'));
const tokenFile = join(dir, 'token');
const trusted = tls.getCACertificates('default');

/** An https server for localhost, with a certificate of its own. */
async function listen(name: string, listener: RequestListener) {
  const [key, cert] = [join(dir, `${name}.key`), join(dir, `${name}.crt`)];
  execFileSync(
    'openssl',
    ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '2']
      .concat(['-subj', '/CN=localhost', '-addext', 'subjectAltName=DNS:localhost', '-keyout', key, '-out', cert]),
    { stdio: 'pipe' },
  );
  const server = createServer({ key: readFileSync(key), cert: readFileSync(cert) }, listener);
  await new Promise<void>(done => server.listen(0, 'localhost', done));
  return { server, cert: readFileSync(cert, 'utf8'), url: `https://localhost:${(server.address() as AddressInfo).port}` };
}

/** What a2p answers, by the `after` of the request, and the requests it got. */
let answers: Record<string, { status?: number; headers?: Record<string, string>; body: unknown }>;
let requests: { method?: string; url?: string; authorization?: string }[];
let a2p: Awaited<ReturnType<typeof listen>>;
const servers: { close(): unknown }[] = [];

const answer: RequestListener = (req, res) => {
  requests.push({ method: req.method, url: req.url, authorization: req.headers.authorization });
  const { status = 200, headers, body } = answers[new URL(req.url!, 'https://a2p').searchParams.get('after') ?? ''];
  res.writeHead(status, headers).end(typeof body === 'string' ? body : JSON.stringify(body));
};

beforeAll(async () => {
  a2p = await listen('a2p', answer);
  servers.push(a2p.server);
  tls.setDefaultCACertificates([...trusted, a2p.cert]);
});
afterAll(() => {
  tls.setDefaultCACertificates(trusted);
  servers.forEach(server => server.close());
  rmSync(dir, { recursive: true });
});
beforeEach(() => {
  writeFileSync(tokenFile, `${TOKEN}\n`);
  requests = [];
  answers = { '': { body: { capacities } } };
});

/** The module in a backend, with its provider connected; `refresh` is one run of its schedule. */
async function start(config: object = {}) {
  let provider: EntityProvider;
  let schedule: SchedulerServiceTaskScheduleDefinition | undefined;
  let run: SchedulerServiceTaskFunction;
  const logger = mockServices.logger.mock();
  await startTestBackend({
    extensionPoints: [[catalogProcessingExtensionPoint, { addEntityProvider: (p: EntityProvider) => (provider = p) } as any]],
    features: [
      a2pModule,
      logger.factory,
      mockServices.rootConfig.factory({ data: { a2p: { baseUrl: a2p.url, tokenFile, ...config } } }),
      mockServices.scheduler.mock({
        createScheduledTaskRunner: definition => {
          schedule = definition;
          return { run: async task => { run = task.fn; } };
        },
      }).factory,
    ],
  });
  const applyMutation = jest.fn();
  await provider!.connect({ applyMutation, refresh: jest.fn() });
  return { applyMutation, logger, schedule, refresh: async (timeout = 5000) => run!(AbortSignal.timeout(timeout)) };
}

const names = (applyMutation: jest.Mock) => applyMutation.mock.lastCall[0].entities.map((e: any) => e.entity.metadata.name);

it('has the schema that a2p publishes', () => {
  const published = resolve(__dirname, '../../../../docs/catalog/v1/catalog.json');
  expect(readFileSync(join(__dirname, 'catalog.json'), 'utf8')).toBe(readFileSync(published, 'utf8'));
});

it('replaces its entities by every page, with GET and the token of the file', async () => {
  answers = {
    '': { body: { capacities: capacities.slice(0, 4), next: 'a/b+c=' } },
    'a/b+c=': { body: { capacities: [], next: 'last' } },
    last: { body: { capacities: capacities.slice(4) } },
  };
  const { applyMutation, logger, refresh } = await start({ baseUrl: `${a2p.url}/` });
  await refresh();
  expect(applyMutation).toHaveBeenCalledTimes(1);
  expect(applyMutation.mock.lastCall[0].type).toBe('full');
  expect(names(applyMutation)).toHaveLength(capacities.length + 2); // and two agents
  // With it, Backstage refuses the entity where another source has one of the same name.
  expect(applyMutation.mock.lastCall[0].entities.every((e: any) => e.locationKey === 'a2p')).toBe(true);
  expect(requests.map(({ method, authorization }) => [method, authorization])).toEqual(Array(3).fill(['GET', `Bearer ${TOKEN}`]));
  expect(requests[0].url).toBe('/catalog/v1/capacities');

  // The next run reads the file again, and a Capacity that left the catalog leaves Backstage.
  writeFileSync(tokenFile, 'a2pr_another');
  answers = { '': { body: { capacities: [] } } };
  await refresh();
  expect(requests[3].authorization).toBe('Bearer a2pr_another');
  expect(names(applyMutation)).toEqual([]);
  expect(logger.error).not.toHaveBeenCalled();
});

it('reads every minute, or as its configuration says', async () => {
  expect((await start()).schedule).toEqual({ frequency: { minutes: 1 }, timeout: { seconds: 30 } });
  const { schedule } = await start({ schedule: { frequency: { minutes: 5 }, timeout: { minutes: 1 } } });
  expect(schedule).toMatchObject({ frequency: { minutes: 5 }, timeout: { minutes: 1 } });
});

const { reason: _, ...withoutReason } = capacities[0];
it.each([
  ['a 401', { '': { status: 401, body: { code: 'unauthorized', content: TOKEN } } }, 'a2p answered 401'],
  ['a 503', { '': { status: 503, body: { code: 'unavailable', content: 'No.' } } }, 'a2p answered 503'],
  ['a 204', { '': { status: 204, body: '' } }, 'a2p answered 204'],
  ['a redirection', { '': { status: 302, headers: { location: '/elsewhere' }, body: { capacities: [] } } }, 'a2p answered 302'],
  ['a page that is not JSON', { '': { body: `<p>${TOKEN}</p>` } }, 'not JSON'],
  ['a Capacity without a reason', { '': { body: { capacities: [withoutReason] } } }, "must have required property 'reason'"],
  ['a member that the schema does not have', { '': { body: { capacities: [{ ...capacities[0], password: TOKEN }] } } }, 'must NOT have additional'],
  ['an address of a merge request that is none', { '': { body: { capacities: [{ ...capacities[0], merge_request: 'no' }] } } }, 'must match format "uri"'],
  ['a second page that fails', { '': { body: { capacities, next: 'x' } }, x: { status: 500, body: {} } }, 'a2p answered 500'],
])('keeps its entities after %s', async (_case, failing, message) => {
  const { applyMutation, logger, refresh } = await start();
  await refresh();
  answers = failing;
  await refresh();
  expect(applyMutation).toHaveBeenCalledTimes(1);
  expect(logger.error).toHaveBeenCalledTimes(1);
  expect(logger.error.mock.lastCall![0]).toContain(message);
  expect(requests.every(({ url }) => url!.startsWith('/catalog/v1/capacities'))).toBe(true);
  expectNoToken(logger);
});

it('keeps its entities without a2p, and without the file of the token', async () => {
  const { server, url, cert } = await listen('stopped', answer);
  tls.setDefaultCACertificates([...trusted, a2p.cert, cert]);
  const { applyMutation, logger, refresh } = await start({ baseUrl: url });
  await refresh();
  expect(applyMutation).toHaveBeenCalledTimes(1);
  await stop(server);
  await refresh();
  expect(logger.error.mock.lastCall![0]).toContain('ECONNREFUSED');
  rmSync(tokenFile);
  await refresh();
  expect(logger.error.mock.lastCall![0]).toContain('ENOENT');
  expect(applyMutation).toHaveBeenCalledTimes(1);
  expectNoToken(logger);
});

it('gives up an answer that does not end, at the timeout of its schedule', async () => {
  const slow = await listen('slow', (_req, res) => res.writeHead(200).write('{"capacities": ['));
  tls.setDefaultCACertificates([...trusted, a2p.cert, slow.cert]);
  const { applyMutation, logger, refresh } = await start({ baseUrl: slow.url });
  await refresh(300);
  await stop(slow.server);
  expect(logger.error).toHaveBeenCalledTimes(1);
  expect(applyMutation).not.toHaveBeenCalled();
});

it('sends no token to an address without TLS', async () => {
  const plain = createHttpServer(answer);
  servers.push(plain);
  await new Promise<void>(done => plain.listen(0, 'localhost', done));
  const { applyMutation, logger, refresh } = await start({ baseUrl: `http://localhost:${(plain.address() as AddressInfo).port}` });
  await refresh();
  expect(logger.error.mock.lastCall![0]).toContain('Protocol "http:" not supported');
  expect(requests).toEqual([]);
  expect(applyMutation).not.toHaveBeenCalled();
  expectNoToken(logger);
});

it('sends no token to a certificate that it cannot verify, whatever Node was told', async () => {
  const unknown = await listen('unknown', answer);
  servers.push(unknown.server);
  const { applyMutation, logger, refresh } = await start({ baseUrl: unknown.url });
  // Jest gives a test a copy of process.env, which Node does not read: this is the one that it reads.
  const { env } = execFileSync.constructor('return process')();
  env.NODE_TLS_REJECT_UNAUTHORIZED = '0';
  try {
    await refresh();
  } finally {
    delete env.NODE_TLS_REJECT_UNAUTHORIZED;
  }
  expect(logger.error.mock.lastCall![0]).toContain('self-signed certificate');
  expect(requests).toEqual([]);
  expect(applyMutation).not.toHaveBeenCalled();
  expectNoToken(logger);
});

function stop(server: Server) {
  server.closeAllConnections();
  return new Promise(done => server.close(done));
}

/** In nothing that was logged, at any level. */
function expectNoToken(logger: ReturnType<typeof mockServices.logger.mock>) {
  const calls = [logger.error, logger.warn, logger.info, logger.debug].flatMap(level => level.mock.calls);
  expect(calls.length).toBeGreaterThan(0);
  expect(JSON.stringify(calls)).not.toContain(TOKEN);
}
