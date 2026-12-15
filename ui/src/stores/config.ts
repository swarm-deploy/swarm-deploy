import { defineStore } from "pinia";

import { fetchUIConfig } from "../api/config";

export const useConfigStore = defineStore("config", {
  state: () => ({
    cronEnabled: false,
    logLinkFields: {} as Record<string, string>,
  }),
  actions: {
    async load() {
      try {
        const { cronEnabled, logLinkFields } = await fetchUIConfig();
        this.cronEnabled = cronEnabled;
        this.logLinkFields = logLinkFields;
      } catch {
        // Keep the defaults when configuration is unavailable.
      }
    },
  },
});
