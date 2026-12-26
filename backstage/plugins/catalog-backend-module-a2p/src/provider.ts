import type { LoggerService, SchedulerServiceTaskRunner } from '@backstage/backend-plugin-api';
import type { EntityProvider, EntityProviderConnection } from '@backstage/plugin-catalog-node';
import Ajv2020, { type ValidateFunction } from 'ajv/dist/2020';
import addFormats from 'ajv-formats';
import type { IncomingMessage } from 'node:http';
import { readFile } from 'node:fs/promises';
import { request } from 'node:https';
import { text } from 'node:stream/consumers';
import schema from './catalog.json';
import { type Capacity, entitiesOf } from './entities';

// Not strict: the schema has a `version`, which is not a keyword.
const ajv = new Ajv2020({ strict: false });
addFormats(ajv);
ajv.addSchema(schema);
const validate = ajv.getSchema(`${schema.$id}#/$defs/capacities_answer`) as ValidateFunction<{ capacities: Capacity[]; next?: string }>;

/** Replaces its entities by what the catalog of a2p has, at each run. A run that fails changes nothing. */
export class A2pEntityProvider implements EntityProvider {
  readonly #options;

  constructor(options: { baseUrl: string; tokenFile: string; logger: LoggerService; runner: SchedulerServiceTaskRunner }) {
    this.#options = options;
  }

  getProviderName() {
    return 'a2p';
  }

  async connect(connection: EntityProviderConnection) {
    const { baseUrl, tokenFile, logger, runner } = this.#options;
    const source = `${baseUrl.replace(/\/+$/, '')}/catalog/v1/capacities`;
    await runner.run({
      id: 'a2p-refresh',
      fn: async signal => {
        try {
          const token = (await readFile(tokenFile, 'utf8')).trim();
          const entities = entitiesOf(await readCapacities(source, token, signal), source);
          await connection.applyMutation({
            type: 'full',
            entities: entities.map(entity => ({ entity, locationKey: this.getProviderName() })),
          });
        } catch (error) {
          // The message only: no error made here, by Node or by the validator has the token or an answer in its message.
          // It is empty when each of several addresses of a host refused, and there is a code.
          const { message, code } = error as NodeJS.ErrnoException;
          logger.error(`The entities of a2p stay as they were: ${message || code}`);
        }
      },
    });
  }
}

async function readCapacities(source: string, token: string, signal: AbortSignal): Promise<Capacity[]> {
  const capacities: Capacity[] = [];
  const url = new URL(source);
  let next: string | undefined;
  do {
    if (next) url.searchParams.set('after', next);
    const page = await get(url, token, signal);
    capacities.push(...page.capacities);
    next = page.next;
  } while (next);
  return capacities;
}

async function get(url: URL, token: string, signal: AbortSignal) {
  // Not fetch: this throws for http, follows no redirect, and `rejectUnauthorized` wins over NODE_TLS_REJECT_UNAUTHORIZED.
  const response = await new Promise<IncomingMessage>((resolve, reject) => {
    request(url, { headers: { authorization: `Bearer ${token}` }, rejectUnauthorized: true, signal }, resolve)
      .on('error', reject)
      .end();
  });
  const body = await text(response);
  if (response.statusCode !== 200) throw new Error(`a2p answered ${response.statusCode}`);
  let answer: unknown;
  try {
    answer = JSON.parse(body);
  } catch {
    throw new Error('the answer of a2p is not JSON'); // the message of JSON.parse quotes the answer
  }
  if (!validate(answer)) throw new Error(`the answer of a2p is not valid: ${ajv.errorsText(validate.errors)}`);
  return answer;
}
