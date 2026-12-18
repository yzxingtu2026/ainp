import { defineStore } from 'pinia';
import { reactive, ref } from 'vue';
import { deleteMemory, fetchMemory, fetchMemoryList, fetchMemoryProfile } from '@/service/api';
export const useMemoryManagementStore = defineStore('memory-management', () => {
  const loading = ref(false);
  const rows = ref<Api.Memory.Item[]>([]);
  const total = ref(0);
  const revisionToken = ref('');
  const profile = ref<Api.Memory.Profile | null>(null);
  const detail = ref<Api.Memory.Item | null>(null);
  const initialFilters = {
    page: 1,
    page_size: 20,
    keyword: '',
    status: null as string | null,
    type: null as string | null,
    sensitivity: null as string | null,
    project_id: '',
    agent_id: null as string | null,
    date_from: null as string | null,
    date_to: null as string | null
  };
  const filters = reactive({ ...initialFilters });
  let listVersion = 0;
  let profileVersion = 0;
  let detailVersion = 0;
  function reset() {
    listVersion++;
    profileVersion++;
    detailVersion++;
    Object.assign(filters, initialFilters);
    loading.value = false;
    rows.value = [];
    total.value = 0;
    revisionToken.value = '';
    profile.value = null;
    detail.value = null;
  }
  async function load() {
    const version = ++listVersion;
    loading.value = true;
    try {
      const { data } = await fetchMemoryList({
        ...filters,
        status: filters.status || '',
        type: filters.type || '',
        sensitivity: filters.sensitivity || '',
        agent_id: filters.agent_id || '',
        date_from: filters.date_from || '',
        date_to: filters.date_to || ''
      });
      if (data && version === listVersion) {
        rows.value = data.items || [];
        total.value = data.total;
        revisionToken.value = data.revision_token;
      }
    } finally {
      if (version === listVersion) loading.value = false;
    }
  }
  async function loadProfile() {
    const version = ++profileVersion;
    const { data } = await fetchMemoryProfile();
    if (version === profileVersion) profile.value = data || null;
  }
  async function open(id: string) {
    const version = ++detailVersion;
    detail.value = null;
    const { data } = await fetchMemory(id);
    if (!data || version !== detailVersion) return false;
    detail.value = data;
    return true;
  }
  async function remove(item: Api.Memory.Item) {
    const { error } = await deleteMemory(item.id, item.revision);
    if (!error) {
      detail.value = null;
      await Promise.all([load(), loadProfile()]);
    }
    return !error;
  }
  return {
    loading,
    rows,
    total,
    revisionToken,
    profile,
    detail,
    filters,
    reset,
    load,
    loadProfile,
    open,
    remove
  };
});
