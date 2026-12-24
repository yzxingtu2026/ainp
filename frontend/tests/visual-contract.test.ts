import { expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import { nextTick } from 'vue';
import { NButton, NDataTable, NMenu } from 'naive-ui';
import { defineAdminApp, installAdminApplication } from '@/composition';
import { transformMenusToVerticalOptions } from '@/layouts/modules/global-menu/modules/vertical-menu-options';
import { useAuthStore } from '@/store/modules/auth';
import { getGlobalMenusByAuthRoutes } from '@/store/modules/route/shared';
import { transformAinPMenusToRoutes } from '@/utils/ainp-menu';
import { adminApplication } from '../examples/downstream-admin/application';
import DeliveryList from '../examples/downstream-admin/src/delivery-list.vue';

vi.mock('@/locales', () => ({ $t: (key: string) => key }));
vi.mock('@/hooks/common/icon', () => ({ useSvgIcon: () => ({ SvgIconVNode: () => undefined }) }));
vi.mock('@/store/modules/auth', async () => {
  const { reactive } = await import('vue');
  const store = reactive({ userInfo: { buttons: ['example.delivery_detail'] } });
  return { useAuthStore: () => store };
});

it('projects a downstream menu and renders the registered list with shared styles and permissions', async () => {
  const application = defineAdminApp({
    ...adminApplication,
    pages: [...adminApplication.pages, { id: 'example_deliveries', owner: 'example.orders', component: DeliveryList }]
  });
  installAdminApplication(application);
  expect(application.modules).not.toContain('demo');

  // Simulated /menus response. The downstream directory omits zone and has a larger Order than AI.
  const routes = transformAinPMenusToRoutes([
    { type: 'directory', id: 'ai.root', title: 'AI', order: 10, zone: 'platform' },
    {
      type: 'menu',
      id: 'ai.models',
      parent_id: 'ai.root',
      title: 'Models',
      order: 1,
      zone: 'platform',
      component: 'view.ai_models'
    },
    { type: 'directory', id: 'example.root', title: 'Fulfilment', order: 800 },
    {
      type: 'menu',
      id: 'example.orders',
      parent_id: 'example.root',
      title: 'Orders',
      order: 20,
      component: 'view.example_orders'
    },
    {
      type: 'menu',
      id: 'example.deliveries',
      parent_id: 'example.root',
      title: 'Deliveries',
      order: 10,
      component: 'view.example_deliveries'
    }
  ]);
  const menus = getGlobalMenusByAuthRoutes(routes);
  expect(menus.map(menu => menu.zone)).toEqual(['business', 'platform']);
  const menu = mount(NMenu, { props: { options: transformMenusToVerticalOptions(menus, false) } });
  expect(menu.findAll('.n-menu-item-group-title').map(title => title.text())).toEqual(['Fulfilment', 'AI']);
  expect(menus[0].children?.map(item => item.label)).toEqual(['Deliveries', 'Orders']);
  menu.unmount();

  const page = application.pages.find(item => item.id === menus[0].children?.[0].key);
  expect(page?.component).toBe(DeliveryList);
  const list = mount(DeliveryList, {
    props: { statusTitle: 'Status', rows: [{ reference: 'D-01', status: 'delivered', statusLabel: 'Delivered' }] }
  });
  const columns = list.getComponent(NDataTable).props('columns');
  expect(columns?.at(-1)).toMatchObject({ key: 'actions', fixed: 'right', width: 180, align: 'left' });
  const tag = list.get('.status-tag--success');
  expect(tag.text()).toBe('Delivered');
  expect(tag.get('.status-tag__dot').attributes('aria-hidden')).toBe('true');
  const link = list.getComponent(NButton);
  expect(link.props()).toMatchObject({ text: true, type: 'primary' });
  await list.get('.table-actions__link').trigger('click');
  expect(list.emitted('detail')).toEqual([['D-01']]);
  useAuthStore().userInfo.buttons = [];
  await nextTick();
  expect(list.getComponent(NDataTable).props('columns')).toHaveLength(2);
  expect(list.find('.table-actions').exists()).toBe(false);
  list.unmount();
});
