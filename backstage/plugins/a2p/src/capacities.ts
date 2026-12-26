import { type Entity, parseEntityRef, RELATION_DEPENDENCY_OF, RELATION_DEPENDS_ON } from '@backstage/catalog-model';
import type { CatalogApi } from '@backstage/plugin-catalog-react';

/** The value of an annotation of a2p. */
export const a2p = (entity: Entity, name: string) => entity.metadata.annotations?.[`a2p.chussenot.github.io/${name}`];

/** A Resource that the provider made: it puts them into a namespace of their own. */
const isCapacity = (entity?: Entity) =>
  entity?.kind === 'Resource' && entity.metadata.namespace === 'a2p' && a2p(entity, 'phase') !== undefined;

/** Whether an entity has the card: a Capacity, or a Component that names a namespace. */
export const isShown = (entity: Entity) =>
  isCapacity(entity) || (entity.kind === 'Component' && a2p(entity, 'namespace') !== undefined);

/** What something names. Without an entity, the catalog of Backstage does not have it. */
export interface Named {
  id: string;
  entity?: Entity;
}

async function related(catalog: CatalogApi, entity: Entity, relation: string): Promise<Named[]> {
  const entityRefs = (entity.relations ?? []).filter(r => r.type === relation).map(r => r.targetRef);
  if (entityRefs.length === 0) return [];
  const { items } = await catalog.getEntitiesByRefs({ entityRefs });
  return entityRefs.map((ref, i) => ({ id: parseEntityRef(ref).name, entity: items[i] }));
}

/** What the card of a Capacity shows beside its own entity. `now` is when it was read: no age is counted later. */
export async function readCapacity(catalog: CatalogApi, entity: Entity) {
  const [dependsOn, dependencyOf] = await Promise.all([
    related(catalog, entity, RELATION_DEPENDS_ON),
    related(catalog, entity, RELATION_DEPENDENCY_OF),
  ]);
  return { now: Date.now(), dependsOn, dependencyOf };
}

/** What the card of a Component shows: the namespace that it names, and the attachments into it with their services. */
export async function readNamespace(catalog: CatalogApi, component: Entity) {
  const name = `namespace.${a2p(component, 'namespace')}`;
  const found = await catalog.getEntityByRef({ kind: 'resource', namespace: 'a2p', name });
  // By its own name: Backstage finds it whatever the case of the annotation.
  const namespace: Named = isCapacity(found) ? { id: found!.metadata.name, entity: found } : { id: name };
  const dependents = namespace.entity ? await related(catalog, namespace.entity, RELATION_DEPENDENCY_OF) : [];
  const attachments = await Promise.all(
    dependents
      .filter(({ entity }) => isCapacity(entity) && entity?.spec?.type === 'attachment')
      .map(async attachment => ({
        attachment,
        services: (await related(catalog, attachment.entity!, RELATION_DEPENDS_ON)).filter(service => service.id !== namespace.id),
      })),
  );
  return { now: Date.now(), namespace, attachments };
}
