import { defineConfig } from "orval";

export default defineConfig({
  controlPlane: {
    input: {
      target: "./bundle/openapi.yaml",
    },
    output: {
      clean: true,
      client: "fetch",
      mode: "tags-split",
      target: "../../components/console/web/src/api/generated/client.ts",
      override: {
        fetch: {
          includeHttpResponseReturnType: false,
        },
        mutator: {
          path: "../../components/console/web/src/api/client.ts",
          name: "httpClient",
        },
      },
    },
  },
});
