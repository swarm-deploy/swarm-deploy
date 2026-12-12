import { defineStore } from "pinia";

export interface PageStatus {
  label: string;
  tone: "success" | "muted";
}

export const usePageStore = defineStore("page", {
  state: () => ({
    title: "",
    status: null as PageStatus | null,
  }),
  actions: {
    setTitle(title: string) {
      this.title = title;
    },
    setStatus(status: PageStatus) {
      this.status = status;
    },
    clearStatus() {
      this.status = null;
    },
  },
});
