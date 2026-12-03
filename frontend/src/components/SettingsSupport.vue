<template>
  <section class="card">
    <h2>Support</h2>
    <p class="hint">
      If something is wrong and you need help, download this file and send it to support. It lists versions, what is
      running, recent problems and the end of each service's log. Passwords, keys and email addresses are masked — look
      through it before you send it.
    </p>
    <a class="download" href="/api/diagnostics" download>Download the support file</a>
  </section>
</template>

<style scoped>
.card {
  padding: clamp(1rem, 3vw, 1.5rem);
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--surface);
  box-shadow: var(--shadow-card);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
h2 {
  margin: 0;
  font-size: 1rem;
}
.hint {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-dim);
  line-height: 1.55;
}
.download {
  align-self: flex-start;
  font-weight: 600;
}
</style>
