import { type Entity, parseEntityRef, stringifyEntityRef } from '@backstage/catalog-model';
import {
  Link,
  Progress,
  ResponseErrorPanel,
  StatusError,
  StatusOK,
  StatusPending,
  StatusWarning,
  StructuredMetadataTable,
} from '@backstage/core-components';
import { useApi } from '@backstage/frontend-plugin-api';
import { catalogApiRef, EntityInfoCard, EntityRefLink, useEntity } from '@backstage/plugin-catalog-react';
import useAsync from 'react-use/esm/useAsync';
import { a2p, type Named, readCapacity, readNamespace } from './capacities';

const STALE_AFTER = 3 * 60_000; // as long as a2p itself takes an observation for current
const AHEAD = -60_000; // an observation in the future by more: the clocks differ, and its age is not known
const FAILED = ['rejected', 'degraded', 'drifted', 'failed'];

export function CapacityCard() {
  const { entity } = useEntity();
  // With a key, so that what was read for one entity is not shown with the next.
  const key = stringifyEntityRef(entity);
  return (
    <EntityInfoCard title="Capacity">
      {entity.kind === 'Component' ? <OfComponent key={key} component={entity} /> : <OfResource key={key} entity={entity} />}
    </EntityInfoCard>
  );
}

function OfResource({ entity }: { entity: Entity }) {
  const catalog = useApi(catalogApiRef);
  const { value, error } = useAsync(() => readCapacity(catalog, entity), [catalog, entity]);
  if (error) return <ResponseErrorPanel error={error} />;
  if (!value) return <Progress />;
  const { now, dependsOn, dependencyOf } = value;
  const [host, secret, mergeRequest, plan] = ['host', 'secret-name', 'merge-request', 'plan'].map(name => a2p(entity, name));
  const rows = {
    Kind: String(entity.spec?.type),
    ...(plan && { Plan: plan }),
    Phase: <Phase entity={entity} now={now} />,
    Owner: <EntityRefLink entityRef={parseEntityRef(String(entity.spec?.owner), { defaultKind: 'group' })} />,
    Provisioner: a2p(entity, 'provisioner'),
    ...(host && { Address: `${host}:${a2p(entity, 'port')}` }),
    ...(secret && {
      Secret: `${secret} in the namespace ${a2p(entity, 'secret-namespace')}`,
      'Keys of the Secret': a2p(entity, 'secret-keys')?.replaceAll(',', ', '),
    }),
    ...(dependsOn.length > 0 && { 'Depends on': <List items={dependsOn} now={now} /> }),
    ...(dependencyOf.length > 0 && { 'Used by': <List items={dependencyOf} now={now} /> }),
    ...(mergeRequest && { 'Merge request': <Link to={mergeRequest}>{mergeRequest}</Link> }),
  };
  return <StructuredMetadataTable metadata={rows} options={{ titleFormat: title => title }} />;
}

function OfComponent({ component }: { component: Entity }) {
  const catalog = useApi(catalogApiRef);
  const { value, error } = useAsync(() => readNamespace(catalog, component), [catalog, component]);
  if (error) return <ResponseErrorPanel error={error} />;
  if (!value) return <Progress />;
  const { now, namespace, attachments } = value;
  const rows = {
    Namespace: <Capacity of={namespace} now={now} />,
    ...(namespace.entity && {
      Attachments:
        attachments.length === 0 ? (
          'none'
        ) : (
          <ul>
            {attachments.map(({ attachment, services }) => (
              <li key={attachment.id}>
                <Capacity of={attachment} now={now} />
                <List items={services} now={now} />
              </li>
            ))}
          </ul>
        ),
    }),
  };
  return <StructuredMetadataTable metadata={rows} options={{ titleFormat: title => title }} />;
}

function List({ items, now }: { items: Named[]; now: number }) {
  return (
    <ul>
      {items.map(item => (
        <li key={item.id}>
          <Capacity of={item} now={now} />
        </li>
      ))}
    </ul>
  );
}

/** One Capacity by its id: a link with its phase, or text when the catalog of Backstage does not have it. */
function Capacity({ of: { id, entity }, now }: { of: Named; now: number }) {
  if (!entity) return <span>{id} (not found)</span>;
  return (
    <>
      <EntityRefLink entityRef={entity}>{id}</EntityRefLink>
      {a2p(entity, 'phase') && <Phase entity={entity} now={now} />}
    </>
  );
}

function Phase({ entity, now }: { entity: Entity; now: number }) {
  const phase = a2p(entity, 'phase')!;
  const observedAt = a2p(entity, 'observed-at');
  const age = observedAt === undefined ? Infinity : now - Date.parse(observedAt);
  const stale = phase === 'unknown' || !(age <= STALE_AFTER && age >= AHEAD);
  let Status = StatusPending;
  if (stale) Status = StatusWarning;
  else if (phase === 'ready') Status = StatusOK;
  else if (FAILED.includes(phase)) Status = StatusError;
  // The text is beside the icon, not in it: Status hides what it has from a screen reader.
  return (
    <span style={{ display: 'flex', alignItems: 'center' }}>
      {' '}
      <Status />
      {phase} ({a2p(entity, 'reason')}){stale && ', stale'}, {observedAt ? `observed ${ago(age)}` : 'never observed'}
    </span>
  );
}

function ago(age: number) {
  const minutes = Math.floor(age / 60_000);
  if (minutes < 1) return 'less than a minute ago';
  if (minutes < 120) return `${minutes} min ago`;
  if (minutes < 48 * 60) return `${Math.floor(minutes / 60)} h ago`;
  return `${Math.floor(minutes / 60 / 24)} days ago`;
}
