import { createFrontendPlugin } from '@backstage/frontend-plugin-api';
import { EntityCardBlueprint } from '@backstage/plugin-catalog-react/alpha';
import { isShown } from './capacities';

const capacityCard = EntityCardBlueprint.make({
  name: 'capacity',
  params: {
    filter: isShown,
    loader: () => import('./CapacityCard').then(m => <m.CapacityCard />),
  },
});

export const a2pPlugin = createFrontendPlugin({
  pluginId: 'a2p',
  extensions: [capacityCard],
});
