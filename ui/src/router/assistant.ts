import { isNavigationFailure, NavigationFailureType, type LocationQueryRaw, type Router } from "vue-router";
import { useAssistantStore } from "../stores/assistant";

export function assistantQuery(currentQuery: LocationQueryRaw, assistant?: string) {
  const query = { ...currentQuery };
  delete query.reply;
  delete query.artifact;
  if (assistant) {
    query.assistant = assistant;
  } else {
    delete query.assistant;
  }
  return query;
}

export function assistantArtifactQuery(currentQuery: LocationQueryRaw, artifact?: string) {
  const query = { ...currentQuery };
  if (artifact) {
    delete query.reply;
    query.artifact = artifact;
  } else {
    delete query.artifact;
  }
  return query;
}

// The drawer selects a fresh chat when the route changes to "new".
export async function openNewAssistantChat(router: Router, query: LocationQueryRaw = router.currentRoute.value.query) {
  const route = router.currentRoute.value;
  if (route.query.assistant === "new") useAssistantStore().newChat();
  const failure = await router.push({ query: assistantQuery(query, "new"), hash: route.hash });
  return !failure || isNavigationFailure(failure, NavigationFailureType.duplicated);
}
