import { afterEach, describe, expect, it } from 'vitest';
import { defineComponent, h } from 'vue';
import { flushPromises, mount } from '@vue/test-utils';
import { createMemoryHistory, createRouter } from 'vue-router';
import { capturePageContext, registerPageContextProvider, usePageContextProvider } from '@/composables/page-context';
import { defineAdminApp, installAdminApplication } from '@/composition';
import { transformAinPMenusToRoutes } from '@/utils/ainp-menu';
import { adminApplication } from '../examples/downstream-admin/application';
import routeCases from './fixtures/page-context-routes.json';

const Empty = defineComponent(() => () => h('div'));
const application = defineAdminApp({
  ...adminApplication,
  pages: [
    ...adminApplication.pages,
    ...['screen', 'welcome', 'owner_fallback'].map(id => ({ id, owner: 'contract.fixture', component: Empty }))
  ]
});
installAdminApplication(application);

const wrappers: Array<ReturnType<typeof mount>> = [];
afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
});

describe('page context route projection', () => {
  it('uses the same route fixtures as the backend', () => {
    for (const fixture of routeCases) {
      const routes = transformAinPMenusToRoutes(fixture.menus as Api.Route.AinPMenu[]);
      const flat = routes.flatMap(route => [route, ...(route.children || [])]);
      expect(flat.find(route => route.meta?.backendMenuId === fixture.menu_id)?.name).toBe(fixture.route);
    }
  });

  it('inherits fallback from the real downstream page registry and dynamic menu', () => {
    const owned = adminApplication.pages.find(page => page.owner === 'example.orders' && page.id === 'example_orders');
    expect(owned).toBeDefined();
    const routes = transformAinPMenusToRoutes([
      {
        id: 'example.orders',
        type: 'menu',
        title: 'Orders',
        order: 0,
        path: '/example/orders',
        component: 'view.example_orders'
      }
    ]);
    const route = routes[0].children![0];
    expect(capturePageContext({ name: route.name })).toEqual({
      schema_version: '1.0',
      page_type: 'example.orders',
      route_name: 'example_orders',
      mode: 'list'
    });
  });

  it('ignores stale providers during route changes and unregisters on unmount', async () => {
    const Provider = defineComponent({
      setup() {
        usePageContextProvider(() => ({
          schema_version: '1.0',
          page_type: 'system.accounts',
          route_name: 'system_accounts',
          mode: 'create'
        }));
        return () => h('div');
      }
    });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        {
          name: 'system_accounts',
          path: '/accounts',
          component: Empty,
          meta: { title: 'Accounts', backendMenuId: 'system.accounts' }
        },
        {
          name: 'example_orders',
          path: '/orders',
          component: Empty,
          meta: { title: 'Orders', backendMenuId: 'example.orders' }
        }
      ]
    });
    await router.push('/accounts');
    const wrapper = mount(Provider, { global: { plugins: [router] } });
    wrappers.push(wrapper);
    expect(capturePageContext(router.currentRoute.value)?.mode).toBe('create');
    await router.push('/orders');
    await flushPromises();
    expect(capturePageContext(router.currentRoute.value)?.page_type).toBe('example.orders');
    wrapper.unmount();
    wrappers.pop();
    expect(capturePageContext()).toBeUndefined();
  });

  it('keeps the single active provider when an older owner unregisters', () => {
    const first = registerPageContextProvider(() => null);
    const second = registerPageContextProvider(() => ({
      schema_version: '1.0',
      page_type: 'system.roles',
      route_name: 'system_roles',
      mode: 'list'
    }));
    try {
      first();
      expect(capturePageContext()?.page_type).toBe('system.roles');
    } finally {
      second();
    }
  });
});
