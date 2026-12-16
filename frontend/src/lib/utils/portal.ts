/**
 * Svelte action: moves the node to document.body while it is mounted.
 *
 * A `position: fixed` popup rendered inside the sticky table header is clipped
 * by the table's scroll container in WebKit (macOS WKWebView), so menus that
 * hang below the table lose their lower part. Mounted in body, the popup is
 * positioned against the viewport only. Svelte 5 also listens for delegated
 * events on document, so handlers keep working outside the app root.
 */
export function portal(node: HTMLElement) {
  document.body.appendChild(node);
  return {
    destroy() {
      node.remove();
    }
  };
}
