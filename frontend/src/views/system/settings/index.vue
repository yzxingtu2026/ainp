<script setup lang="tsx">
import { computed, h, onMounted, ref } from 'vue';
import type { MenuOption } from 'naive-ui';
import { $t } from '@/locales';
import SvgIcon from '@/components/custom/svg-icon.vue';
import { fetchSettingList } from '@/service/api';
import SettingPanel from './setting-panel.vue';

defineOptions({ name: 'SystemSettings' });

const loading = ref(false);
const categories = ref<Api.Setting.Category[]>([]);
const activeCategoryKey = ref('');
const activeTabKey = ref('');

const activeCategory = computed(() => categories.value.find(item => item.key === activeCategoryKey.value) || null);

const categoryMenuOptions = computed<MenuOption[]>(() =>
  categories.value.map(category => ({
    label: category.title,
    key: category.key,
    icon: () => h(SvgIcon, { icon: category.icon, localIcon: category.local_icon })
  }))
);

interface SettingTab {
  key: string;
  label: string;
  definitions: Api.Setting.Definition[];
}

// 分组由后端设置契约（category.groups + definition.group_key）驱动；
// 未归组的设置项落回独立 tab，后端新增设置无需改前端。
const activeTabs = computed<SettingTab[]>(() => {
  const category = activeCategory.value;
  if (!category) return [];
  const tabs: SettingTab[] = (category.groups || [])
    .map(group => ({
      key: group.key,
      label: group.title,
      definitions: category.definitions.filter(item => item.group_key === group.key)
    }))
    .filter(tab => tab.definitions.length > 0);
  const grouped = new Set(tabs.flatMap(tab => tab.definitions.map(item => item.key)));
  for (const definition of category.definitions) {
    if (!grouped.has(definition.key)) tabs.push({ key: definition.key, label: definition.title, definitions: [definition] });
  }
  return tabs;
});

const activeTab = computed(() => activeTabs.value.find(tab => tab.key === activeTabKey.value) || activeTabs.value[0] || null);

async function loadSettings() {
  loading.value = true;
  try {
    const { data, error } = await fetchSettingList();
    if (error || !data) {
      categories.value = [];
      return;
    }
    categories.value = data.categories || [];
    const category = categories.value.find(item => item.key === activeCategoryKey.value) || categories.value[0];
    activeCategoryKey.value = category?.key || '';
    if (!activeTabs.value.some(tab => tab.key === activeTabKey.value)) {
      activeTabKey.value = activeTabs.value[0]?.key || '';
    }
  } finally {
    loading.value = false;
  }
}

function handleCategoryChange(key: string) {
  activeCategoryKey.value = key;
  activeTabKey.value = activeTabs.value[0]?.key || '';
}

onMounted(loadSettings);
</script>

<template>
  <div class="h-full min-h-0 flex-col-stretch gap-16px overflow-x-hidden overflow-y-auto">
    <NCard :title="$t('page.setting.title')" :bordered="false" class="card-wrapper" :loading="loading">
      <NEmpty v-if="!loading && categories.length === 0" :description="$t('page.setting.empty')" />
      <div v-else-if="categories.length > 0" class="flex gap-16px lt-md:flex-col">
        <div class="w-220px shrink-0 lt-md:w-full">
          <NMenu :value="activeCategoryKey" :options="categoryMenuOptions" @update:value="handleCategoryChange" />
        </div>
        <div class="min-w-0 flex-1">
          <NSpace v-if="activeCategory" class="mb-12px" vertical :size="8">
            <div class="text-16px font-600">{{ activeCategory.title }}</div>
            <div v-if="activeCategory.description" class="text-13px text-gray-500">
              {{ activeCategory.description }}
            </div>
            <NTabs
              v-if="activeTabs.length > 1"
              type="line"
              :value="activeTabKey"
              @update:value="value => (activeTabKey = String(value))"
            >
              <NTab v-for="tab in activeTabs" :key="tab.key" :name="tab.key">
                {{ tab.label }}
              </NTab>
            </NTabs>
          </NSpace>

          <NSpace v-if="activeTab" vertical :size="16">
            <SettingPanel
              v-for="definition in activeTab.definitions"
              :key="definition.key"
              :definition="definition"
              @saved="loadSettings"
            />
          </NSpace>
          <NEmpty v-else-if="!loading" :description="$t('page.setting.empty')" />
        </div>
      </div>
    </NCard>
  </div>
</template>