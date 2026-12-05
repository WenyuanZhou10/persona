// The photo blocks (AttachedPhotos.tsx, PhotoGrid.tsx) draw only for a message with attached photos or a step with
// images, so their code loads with the first such message , not with the first screen
// (src/startup-preload.ts FIRST_SCREEN_BUDGET). Only first-screen code imports this module.
import { Suspense, type ComponentProps } from "react";
import { lazyPage } from "../../lib/lazy-page";

const LoadedAttachedPhotos = lazyPage(() => import("./AttachedPhotos").then((m) => m.AttachedPhotos));
const LoadedPhotoGrid = lazyPage(() => import("./PhotoGrid").then((m) => m.PhotoGrid));

export function AttachedPhotos(props: ComponentProps<typeof LoadedAttachedPhotos>) {
  return <Suspense fallback={null}><LoadedAttachedPhotos {...props} /></Suspense>;
}

export function PhotoGrid(props: ComponentProps<typeof LoadedPhotoGrid>) {
  return <Suspense fallback={null}><LoadedPhotoGrid {...props} /></Suspense>;
}
