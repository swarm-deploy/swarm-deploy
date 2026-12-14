import { apiRequest } from "./client";

interface UIConfigResponse {
  web: {
    ui: {
      cronEnabled?: boolean;
      logViewer: {
        linkFields: Record<string, string>;
      };
    };
  };
}

export async function fetchUIConfig() {
  const config = await apiRequest<UIConfigResponse>("/api/v1/config");
  return {
    logLinkFields: config.web.ui.logViewer.linkFields ?? {},
    cronEnabled: config.web.ui.cronEnabled === true,
  };
}
