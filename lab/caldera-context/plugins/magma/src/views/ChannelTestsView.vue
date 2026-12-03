<script setup>
import { inject, onMounted, onBeforeUnmount, ref } from "vue";

const api = inject("$api");
const agents = ref([]);
const selectedPaw = ref("");
const testData = ref("SPM-TEST-hello");
const run = ref(null);
const history = ref([]);
const error = ref("");
const busy = ref(false);
let poller;

async function loadAgents() {
  try {
    const response = await api.get("/api/v2/agents");
    agents.value = response.data;
  } catch (err) {
    error.value = err.response?.data?.message || "Could not load agents";
  }
}

async function refreshRun() {
  if (!run.value) return;
  try {
    const response = await api.get(`/api/v2/channel-tests/${run.value.run_id}`);
    run.value = response.data;
  } catch (err) {
    error.value = err.response?.data?.message || "Could not load test run";
  }
}

async function loadHistory() {
  try {
    const response = await api.get("/api/v2/channel-tests");
    history.value = response.data;
  } catch (err) {
    error.value = err.response?.data?.message || "Could not load test history";
  }
}

async function selectRun(runId) {
  run.value = { run_id: runId };
  await refreshRun();
}

async function startRun() {
  if (!selectedPaw.value || busy.value) return;
  error.value = "";
  const byteLength = new TextEncoder().encode(testData.value).length;
  if (byteLength < 1 || byteLength > 256) {
    error.value = "Test string must contain 1–256 UTF-8 bytes";
    return;
  }
  busy.value = true;
  try {
    const response = await api.post("/api/v2/channel-tests", {
      paw: selectedPaw.value,
      data: testData.value,
    });
    run.value = response.data;
    await refreshRun();
    await loadHistory();
  } catch (err) {
    error.value = err.response?.data?.message || "Could not start test run";
  } finally {
    busy.value = false;
  }
}

async function startWhoami() {
  if (!selectedPaw.value || busy.value) return;
  error.value = "";
  busy.value = true;
  try {
    const response = await api.post("/api/v2/channel-tests/whoami", { paw: selectedPaw.value });
    run.value = response.data;
    await refreshRun();
    await loadHistory();
  } catch (err) {
    error.value = err.response?.data?.message || "Could not schedule whoami";
  } finally {
    busy.value = false;
  }
}

onMounted(async () => {
  await Promise.all([loadAgents(), loadHistory()]);
  if (history.value.length) await selectRun(history.value[0].run_id);
  poller = setInterval(refreshRun, 3000);
});
onBeforeUnmount(() => clearInterval(poller));
</script>

<template>
  <section class="content">
    <h2>Channel tests</h2>
    <p>Choose an agent and start a test series. The result table refreshes automatically.</p>
    <div class="field is-grouped">
      <div class="control">
        <div class="select">
          <select v-model="selectedPaw" aria-label="Agent">
            <option value="" disabled>Select agent</option>
            <option v-for="agent in agents" :key="agent.paw" :value="agent.paw">
              {{ agent.paw }} — {{ agent.host }}
            </option>
          </select>
        </div>
      </div>
      <div class="control">
        <input v-model="testData" class="input" type="text" aria-label="Test string" placeholder="Test string" />
      </div>
      <div class="control">
        <button class="button is-primary" :disabled="!selectedPaw || !testData || busy" @click="startRun">
          Start test
        </button>
      </div>
      <div class="control">
        <button class="button is-info" :disabled="!selectedPaw || busy" @click="startWhoami">
          Проверить whoami через все каналы
        </button>
      </div>
    </div>
    <p v-if="error" class="has-text-danger" role="alert">{{ error }}</p>
    <div v-if="history.length" class="field">
      <label class="label" for="channel-test-history">Saved runs</label>
      <div class="select">
        <select id="channel-test-history" :value="run?.run_id" @change="selectRun($event.target.value)">
          <option v-for="item in history" :key="item.run_id" :value="item.run_id">
            {{ item.created_at }} · {{ item.paw }} · {{ item.run_id }}
          </option>
        </select>
      </div>
    </div>
    <template v-if="run">
      <p>Run: {{ run.run_id }} · Agent: {{ run.paw }}</p>
      <table class="table is-striped is-fullwidth">
        <thead><tr><th>Channel</th><th>Test ID</th><th>Status</th><th>Expected</th><th>Received</th></tr></thead>
        <tbody>
          <tr v-for="test in run.tests.filter(item => item.channel !== 'whoami')" :key="test.test_id">
            <td>{{ test.channel }}</td><td>{{ test.test_id }}</td><td>{{ test.status }}</td>
            <td>{{ test.expected }}</td><td>{{ test.received ?? '—' }}</td>
          </tr>
        </tbody>
      </table>
    </template>
  </section>
</template>
