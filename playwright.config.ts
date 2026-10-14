// Default CLI discovery uses the same isolated API and complete browser suite
// as CI, rather than accidentally reading the production API from local env.
export { default } from "./playwright.public-api.config";
