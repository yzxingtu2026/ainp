<script setup lang="ts">
import { $t } from '@/locales';
import StatusTag from '@/components/common/status-tag.vue';
import { statusKindOf } from '@/hooks/common/status-tag';
import { useAssistantPersonalization } from '@/composables/use-assistant-personalization';
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { clearMemories, correctMemory, fetchUserPreferences, updateUserPreferences } from '@/service/api';
import { useAppStore } from '@/store/modules/app';
import { useMemoryManagementStore } from '@/store/modules/memory-management';
import { formatDateTime } from '@/utils/datetime';

type Label = keyof App.I18n.Schema['page']['memoryWorkbench'];
type ExperienceNote = NonNullable<Api.Memory.Profile['experiences']>[number];
const tr = (key: Label) => $t(`page.memoryWorkbench.${key}`);
const route = useRoute();
const router = useRouter();
const appStore = useAppStore();
const store = useMemoryManagementStore();
const view = ref(
  ['timeline', 'all', 'experience'].includes(String(route.query.view)) ? String(route.query.view) : 'profile'
);
const detailOpen = ref(false);
const experienceOpen = ref(false);
const experienceDetail = ref<ExperienceNote | null>(null);
const experiencePage = ref(1);
const experiencePageSize = 10;
const correctionOpen = ref(false);
const clearOpen = ref(false);
const clearConfirm = ref('');
const preference = ref<Api.Setting.Definition | null>(null);
const autoMemoryEnabled = computed(() => preference.value?.values.auto_memory_enabled !== false);
const historyEnabled = computed(() => preference.value?.values.history_reference_enabled !== false);
const scopeFields = { project: 'project_id', agent: 'agent_id', before: 'before_date' };
const clearScope = ref<'all' | keyof typeof scopeFields>('all');
const clearSelector = ref('');
const clearToken = ref('');
const personalization = useAssistantPersonalization();
function startClear() {
  clearToken.value = store.revisionToken;
  clearScope.value = 'all';
  clearSelector.value = '';
  clearConfirm.value = '';
  clearOpen.value = true;
}

const preferenceSaving = ref(false);
const correction = reactive({
  summary: '',
  content: '',
  local_date: null as string | null,
  date_precision: 'exact_day'
});

const timeline = computed(() => {
  const groups = new Map<string, Api.Memory.Item[]>();
  for (const item of store.rows.filter(row => ['active', 'superseded'].includes(row.status))) {
    const key = item.local_date?.slice(0, 10) || tr('unknownDate');
    groups.set(key, [...(groups.get(key) || []), item]);
  }
  return [...groups.entries()];
});
const experiences = computed(() => store.profile?.experiences ?? []);
const experienceRows = computed(() =>
  experiences.value.slice((experiencePage.value - 1) * experiencePageSize, experiencePage.value * experiencePageSize)
);
watch(
  () => experiences.value.length,
  () => {
    experiencePage.value = 1;
  }
);
function showExperience(note: ExperienceNote) {
  experienceDetail.value = note;
  experienceOpen.value = true;
}
function experienceKind(kind: string): Label {
  return kind === 'success' ? 'kindSuccess' : 'kindFailure';
}
function experienceConfidence(value?: string): Label {
  return value === 'confirmed' ? 'expConfirmed' : value === 'observed' ? 'expObserved' : 'expDerived';
}
const labels: Record<string, Label> = {
  preferred_address: 'profileAddress',
  preferences: 'preference',
  facts: 'fact',
  exact_day: 'exactDay',
  exact_time: 'exactTime',
  approximate: 'approx',
  range: 'range',
  unknown: 'unknown',
  user_statement: 'userStatement',
  assistant_inference: 'inference',
  tool: 'toolSource',
  knowledge: 'knowledgeSource',
  web: 'webSource'
};
function displayLabel(value: string) {
  return labels[value] ? tr(labels[value]) : value;
}
const profileEntries = computed(() =>
  Object.entries(store.profile?.profile || {}).flatMap(([key, value]) => {
    if (typeof value === 'string' && value) return [{ key, label: displayLabel(key), value }];
    if (!value || typeof value !== 'object') return [];
    return Object.entries(value).map(([field, text]) => ({
      key: key + '.' + field,
      label: displayLabel(key) + ' · ' + displayLabel(field),
      value: String(text)
    }));
  })
);
const drawerWidth = computed(() => (appStore.isMobile ? '100%' : 560));
const statusLabel = computed<Record<string, string>>(() => ({
  active: tr('active'),
  superseded: tr('superseded'),
  revoked: tr('revoked'),
  deleted: tr('deleted'),
  observing: tr('observing'),
  expired: tr('expired')
}));

watch(view, async value => {
  await router.replace({ query: { ...route.query, view: value } });
  store.filters.page = 1;
  await store.load();
});

async function loadPreference() {
  const { data } = await fetchUserPreferences();
  if (data) preference.value = data;
}

async function savePreference(key: 'auto_memory_enabled' | 'history_reference_enabled', value: boolean) {
  if (!preference.value) return;
  preferenceSaving.value = true;
  const values = { ...preference.value.values, [key]: value };
  try {
    const { data, error } = await updateUserPreferences(preference.value.revision, values);
    if (error) {
      await loadPreference();
      return;
    }
    if (data) preference.value = data;
    await store.loadProfile();
    personalization.reset();
  } finally {
    preferenceSaving.value = false;
  }
}

async function show(item: { id: string }) {
  detailOpen.value = await store.open(item.id);
}

function startCorrection() {
  if (!store.detail) return;
  Object.assign(correction, {
    summary: store.detail.summary,
    content: store.detail.content,
    local_date: store.detail.local_date?.slice(0, 10) || null,
    date_precision: store.detail.date_precision
  });
  correctionOpen.value = true;
}

async function saveCorrection() {
  if (!store.detail) return;
  const { error } = await correctMemory({
    id: store.detail.id,
    revision: store.detail.revision,
    ...correction,
    local_date: correction.local_date || ''
  });
  if (!error) {
    correctionOpen.value = false;
    detailOpen.value = false;
    await Promise.all([store.load(), store.loadProfile()]);
    personalization.reset();
    window.$message?.success(tr('corrected'));
  }
}

async function clearAll() {
  if (clearConfirm.value !== tr('confirmWord') || (clearScope.value !== 'all' && !clearSelector.value.trim())) return;
  const { error } = await clearMemories({
    scope: clearScope.value,
    revision_token: clearToken.value,
    ...(clearScope.value === 'all' ? {} : { [scopeFields[clearScope.value]]: clearSelector.value.trim() })
  });
  if (!error) {
    clearOpen.value = false;
    clearConfirm.value = '';
    await Promise.all([store.load(), store.loadProfile()]);
    personalization.reset();
    window.$message?.success(tr('forgotten'));
  } else {
    clearOpen.value = false;
    await store.load();
  }
}

async function deleteDetail() {
  if (!store.detail) return;
  if (await store.remove(store.detail)) {
    detailOpen.value = false;
    personalization.reset();
  }
}

function search() {
  store.filters.page = 1;
  store.load();
}

onUnmounted(store.reset);
onMounted(() => Promise.all([store.load(), store.loadProfile(), loadPreference()]));
</script>

<template>
  <div class="min-h-500px flex-col-stretch gap-16px">
    <header class="flex flex-wrap items-center justify-between gap-12px">
      <div>
        <h1 class="m-0 text-24px font-semibold">{{ tr('title') }}</h1>
        <NText depth="3">{{ tr('intro') }}</NText>
      </div>
      <NSpace align="center">
        <NSwitch
          :value="autoMemoryEnabled"
          :aria-label="tr('auto')"
          :disabled="!preference || preferenceSaving"
          @update:value="savePreference('auto_memory_enabled', $event)"
        />
        <NText>{{ tr('auto') }}</NText>
        <NSwitch
          :value="historyEnabled"
          :aria-label="tr('history')"
          :disabled="!preference || preferenceSaving"
          @update:value="savePreference('history_reference_enabled', $event)"
        />
        <NText>{{ tr('history') }}</NText>
        <NButton quaternary @click="router.back()">
          <template #icon><SvgIcon icon="ph:arrow-left" /></template>
          {{ tr('back') }}
        </NButton>
        <NButton type="error" ghost :disabled="!store.revisionToken" @click="startClear">{{ tr('clear') }}</NButton>
      </NSpace>
    </header>

    <NCard :bordered="false">
      <NTabs v-model:value="view" type="line" animated>
        <NTabPane name="profile" :tab="tr('profile')">
          <NSpin :show="store.loading">
            <NDescriptions v-if="profileEntries.length" bordered label-placement="left" :column="1">
              <NDescriptionsItem v-for="entry in profileEntries" :key="entry.key" :label="entry.label">
                <NText strong>{{ entry.value }}</NText>
              </NDescriptionsItem>
            </NDescriptions>
            <NEmpty v-else :description="tr('noProfile')" />
          </NSpin>
        </NTabPane>

        <NTabPane name="experience" :tab="tr('experience')">
          <NList v-if="experiences.length" bordered>
            <NListItem
              v-for="note in experienceRows"
              :key="note.title + note.sources.map(source => source.id).join()"
              class="cursor-pointer"
              @click="showExperience(note)"
            >
              <NThing :title="note.title" :description="note.summary">
                <template #header-extra>
                  <StatusTag :kind="statusKindOf('experienceKind', note.kind)" :label="tr(experienceKind(note.kind))" />
                </template>
              </NThing>
            </NListItem>
          </NList>
          <NEmpty v-else :description="tr('noExperience')" />
          <div v-if="experiences.length > experiencePageSize" class="mt-16px flex justify-end">
            <NPagination
              v-model:page="experiencePage"
              :page-size="experiencePageSize"
              :item-count="experiences.length"
            />
          </div>
        </NTabPane>
        <NTabPane name="timeline" :tab="tr('timeline')">
          <div class="mb-16px grid gap-12px md:grid-cols-4">
            <NDatePicker
              v-model:formatted-value="store.filters.date_from"
              value-format="yyyy-MM-dd"
              type="date"
              clearable
            />
            <NDatePicker
              v-model:formatted-value="store.filters.date_to"
              value-format="yyyy-MM-dd"
              type="date"
              clearable
            />
            <AppSelect
              v-model:value="store.filters.type"
              clearable
              :placeholder="tr('type')"
              :options="[
                { label: tr('preference'), value: 'preference' },
                { label: tr('fact'), value: 'fact' },
                { label: tr('context'), value: 'context' },
                { label: tr('event'), value: 'event' }
              ]"
            />
            <NButton @click="search">{{ tr('filter') }}</NButton>
          </div>
          <NSpin :show="store.loading">
            <section v-for="[date, items] in timeline" :key="date" class="mb-24px">
              <div class="timeline-date-header sticky top-0 z-1">
                <div class="timeline-date-icon" aria-hidden="true">
                  <SvgIcon :icon="date === tr('unknownDate') ? 'ph:calendar-x' : 'ph:calendar-blank'" />
                </div>
                <NText strong class="timeline-date-label">{{ date }}</NText>
                <NText depth="3" class="ml-auto text-13px">{{ items.length }} {{ tr('count') }}</NText>
              </div>
              <NList bordered class="timeline-memory-list">
                <NListItem v-for="item in items" :key="item.id" class="cursor-pointer" @click="show(item)">
                  <NThing :title="item.summary" :description="item.content">
                    <template #header-extra>
                      <StatusTag kind="neutral" :label="displayLabel(item.date_precision)" />
                    </template>
                  </NThing>
                </NListItem>
              </NList>
            </section>
            <NEmpty v-if="!timeline.length" :description="tr('noDates')" />
          </NSpin>
        </NTabPane>

        <NTabPane name="all" :tab="tr('all')">
          <div class="mb-16px grid gap-12px md:grid-cols-[minmax(180px,1fr)_minmax(180px,1fr)_minmax(180px,1fr)_96px]">
            <NInput
              v-model:value="store.filters.project_id"
              clearable
              :placeholder="tr('project')"
              @keyup.enter="search"
            />
            <NInput
              v-model:value="store.filters.keyword"
              clearable
              :placeholder="tr('searchHint')"
              @keyup.enter="search"
            />
            <AppSelect
              v-model:value="store.filters.status"
              clearable
              :placeholder="tr('status')"
              :options="Object.entries(statusLabel).map(([value, label]) => ({ value, label }))"
            />
            <AppSelect
              v-model:value="store.filters.sensitivity"
              clearable
              :placeholder="tr('sensitivity')"
              :options="[
                { label: tr('normal'), value: 'normal' },
                { label: tr('sensitive'), value: 'sensitive' },
                { label: tr('restricted'), value: 'restricted' }
              ]"
            />
            <NButton class="w-full" @click="search">
              <template #icon><SvgIcon icon="ph:magnifying-glass" /></template>
              {{ tr('search') }}
            </NButton>
          </div>
          <NList bordered>
            <NListItem v-for="item in store.rows" :key="item.id" class="cursor-pointer" @click="show(item)">
              <NThing :title="item.summary" :description="item.content" />
              <template #suffix>
                <StatusTag :kind="statusKindOf('memoryStatus', item.status)" :label="statusLabel[item.status] || item.status" />
              </template>
            </NListItem>
          </NList>
          <NEmpty v-if="!store.rows.length" :description="tr('noMatches')" />
          <div v-if="store.total > store.filters.page_size" class="mt-16px flex justify-end">
            <NPagination
              v-model:page="store.filters.page"
              :page-size="store.filters.page_size"
              :item-count="store.total"
              @update:page="store.load"
            />
          </div>
        </NTabPane>
      </NTabs>
    </NCard>

    <NDrawer v-model:show="detailOpen" :width="drawerWidth" placement="right">
      <NDrawerContent :title="tr('detail')" closable>
        <template v-if="store.detail">
          <NSpace vertical size="large">
            <div>
              <StatusTag :kind="statusKindOf('memoryStatus', store.detail.status)" :label="statusLabel[store.detail.status]" />
              <StatusTag kind="neutral" class="ml-8px" :label="tr(store.detail.type)" />
              <NText v-if="store.detail.project_id">· {{ tr('project') }} {{ store.detail.project_id }}</NText>
            </div>
            <h2 class="m-0 break-words text-20px">{{ store.detail.summary }}</h2>
            <NText class="break-words">{{ store.detail.content }}</NText>
            <NDescriptions bordered :column="1" label-placement="left">
              <NDescriptionsItem :label="tr('occurred')">
                {{
                  store.detail.occurred_at
                    ? formatDateTime(store.detail.occurred_at)
                    : store.detail.local_date || tr('unknown')
                }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('observed')">
                {{ formatDateTime(store.detail.observed_at) }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('recorded')">
                {{ formatDateTime(store.detail.recorded_at) }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('precision')">
                {{ displayLabel(store.detail.date_precision) }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('validity')">
                {{ store.detail.valid_from ? formatDateTime(store.detail.valid_from) : tr('openStart') }} -
                {{ store.detail.valid_to ? formatDateTime(store.detail.valid_to) : tr('openEnd') }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('confidence')">
                {{ Math.round(store.detail.confidence * 100) }}%
              </NDescriptionsItem>
            </NDescriptions>
            <div>
              <h3>{{ tr('source') }}</h3>
              <NList bordered>
                <NListItem v-for="source in store.detail.evidence || []" :key="source.id">
                  <NThing
                    :title="displayLabel(source.source_kind)"
                    :description="
                      source.revoked_at ? tr('sourceRevoked') : `${tr('recorded')} ${formatDateTime(source.created_at)}`
                    "
                  />
                  <NText v-if="!source.revoked_at && source.conversation_id" depth="3">
                    {{ tr('conversation') }} · {{ source.conversation_id }} / {{ source.message_id }}
                  </NText>
                </NListItem>
              </NList>
            </div>
          </NSpace>
        </template>
        <template #footer>
          <NSpace v-if="store.detail" justify="end">
            <NButton v-if="store.detail.status === 'active'" @click="startCorrection">{{ tr('edit') }}</NButton>
            <NPopconfirm v-if="!['deleted', 'revoked'].includes(store.detail.status)" @positive-click="deleteDetail">
              <template #trigger>
                <NButton type="error" ghost>{{ tr('remove') }}</NButton>
              </template>
              {{ tr('confirmDelete') }}
            </NPopconfirm>
          </NSpace>
        </template>
      </NDrawerContent>
    </NDrawer>

    <NDrawer v-model:show="experienceOpen" :width="drawerWidth" placement="right">
      <NDrawerContent :title="tr('experienceDetail')" closable>
        <template v-if="experienceDetail">
          <NSpace vertical size="large">
            <div>
              <StatusTag :kind="statusKindOf('experienceKind', experienceDetail.kind)" :label="tr(experienceKind(experienceDetail.kind))" />
              <StatusTag :kind="statusKindOf('confidence', experienceDetail.confidence)" class="ml-8px" :label="tr(experienceConfidence(experienceDetail.confidence))" />
            </div>
            <h2 class="m-0 break-words text-20px">{{ experienceDetail.title }}</h2>
            <NText class="break-words">{{ experienceDetail.summary }}</NText>
            <NDescriptions bordered :column="1" label-placement="left">
              <NDescriptionsItem :label="tr('recorded')">
                {{ experienceDetail.created_at ? formatDateTime(experienceDetail.created_at) : tr('unknown') }}
              </NDescriptionsItem>
              <NDescriptionsItem :label="tr('validity')">
                {{ experienceDetail.created_at ? formatDateTime(experienceDetail.created_at) : tr('openStart') }} -
                {{ experienceDetail.expires_at ? formatDateTime(experienceDetail.expires_at) : tr('openEnd') }}
              </NDescriptionsItem>
            </NDescriptions>
            <div>
              <h3>{{ tr('source') }}</h3>
              <NList bordered>
                <NListItem v-for="source in experienceDetail.sources" :key="source.id">
                  <NText v-if="source.trace" depth="3" class="mr-8px text-12px">
                    {{ tr('traceSource') }} · {{ source.id }}
                  </NText>
                  <NButton v-else text @click="show(source)">
                    {{ tr('source') }} · {{ source.id }}
                  </NButton>
                </NListItem>
              </NList>
            </div>
          </NSpace>
        </template>
      </NDrawerContent>
    </NDrawer>

    <NModal v-model:show="correctionOpen" preset="card" :title="tr('editTitle')" class="w-620px max-w-95vw">
      <NAlert type="info" class="mb-16px">{{ tr('editHint') }}</NAlert>
      <NForm label-placement="top">
        <NFormItem :label="tr('summary')"><NInput v-model:value="correction.summary" maxlength="512" /></NFormItem>
        <NFormItem :label="tr('content')">
          <NInput v-model:value="correction.content" type="textarea" :autosize="{ minRows: 3, maxRows: 8 }" />
        </NFormItem>
        <div class="grid gap-12px sm:grid-cols-2">
          <NFormItem :label="tr('date')">
            <NDatePicker
              v-model:formatted-value="correction.local_date"
              value-format="yyyy-MM-dd"
              type="date"
              clearable
            />
          </NFormItem>
          <NFormItem :label="tr('datePrecision')">
            <AppSelect
              v-model:value="correction.date_precision"
              :options="[
                { label: tr('exactDay'), value: 'exact_day' },
                { label: tr('approx'), value: 'approximate' },
                { label: tr('unknown'), value: 'unknown' }
              ]"
            />
          </NFormItem>
        </div>
      </NForm>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="correctionOpen = false">{{ tr('cancel') }}</NButton>
          <NButton type="primary" @click="saveCorrection">{{ tr('save') }}</NButton>
        </NSpace>
      </template>
    </NModal>

    <NModal v-model:show="clearOpen" preset="card" :title="tr('clearTitle')" class="w-480px max-w-95vw">
      <NAlert type="error" class="mb-16px">
        {{ tr('clearHint') }}
      </NAlert>
      <NSpace vertical>
        <AppSelect
          v-model:value="clearScope"
          :options="
            ['all', 'project', 'agent', 'before'].map(value => ({
              value,
              label: tr(value as 'all' | 'project' | 'agent' | 'before')
            }))
          "
          @update:value="clearSelector = ''"
        />
        <NDatePicker
          v-if="clearScope === 'before'"
          v-model:formatted-value="clearSelector"
          type="date"
          value-format="yyyy-MM-dd"
        />
        <NInput
          v-else-if="clearScope !== 'all'"
          v-model:value="clearSelector"
          :placeholder="tr(clearScope === 'agent' ? 'agent' : 'project')"
        />
        <NInput v-model:value="clearConfirm" :placeholder="tr('confirmHint')" />
      </NSpace>
      <template #footer>
        <NSpace justify="end">
          <NButton @click="clearOpen = false">{{ tr('cancel') }}</NButton>
          <NButton
            type="error"
            :disabled="clearConfirm !== tr('confirmWord') || (clearScope !== 'all' && !clearSelector?.trim())"
            @click="clearAll"
          >
            {{ tr('confirmClear') }}
          </NButton>
        </NSpace>
      </template>
    </NModal>
  </div>
</template>

<style scoped>
.timeline-date-header {
  display: flex;
  min-height: 44px;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border: 1px solid rgb(var(--primary-color) / 16%);
  border-radius: 6px;
  background: rgb(var(--primary-color) / 6%);
  backdrop-filter: blur(8px);
}

.timeline-date-icon {
  display: grid;
  width: 28px;
  height: 28px;
  flex: 0 0 28px;
  place-items: center;
  border-radius: 6px;
  background: rgb(var(--primary-color) / 12%);
  color: rgb(var(--primary-color));
  font-size: 16px;
}

.timeline-date-label {
  font-size: 15px;
  line-height: 1.4;
}

.timeline-memory-list {
  margin-top: 8px;
  overflow: hidden;
  border-radius: 6px;
}
</style>
