import { clearFirebase, firebaseConfigured } from "./firebase.ts";

if (!firebaseConfigured()) {
  console.error("Firebase Admin env is missing (FIREBASE_PROJECT_ID / CLIENT_EMAIL / PRIVATE_KEY).");
  process.exit(1);
}

const result = await clearFirebase();
console.log(JSON.stringify(result));
