<script lang="ts">
  import '../app.css';
  import Nav from '#lib/Nav.svelte';
  let { children } = $props();
</script>

<a class="skip-link" href="#main-content">Skip to content</a>
<div class="shell">
  <Nav />
  <main id="main-content" class="app" tabindex="-1">{@render children()}</main>
</div>
