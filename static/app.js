(() => {
  const feedRefreshInterval = 15 * 60 * 1000;
  const visibleCount = document.querySelector("[data-visible-count]");
  const search = document.querySelector("[data-search]");
  const kindFilter = document.querySelector("[data-kind-filter]");
  const sourceFilter = document.querySelector("[data-source-filter]");
  const ageFilter = document.querySelector("[data-age-filter]");
  const clearFilters = document.querySelector("[data-clear-filters]");
  const batchSize = 20;
  let totalVisible = 0;

  const updateVisibleCount = () => {
    visibleCount.textContent = totalVisible;
  };

  const matches = (story) => {
    const query = search.value.trim().toLowerCase();
    const age = Number(ageFilter.value);
    const published = Number(story.dataset.published);
    const ageMatch =
      !age || !published || Date.now() / 1000 - published <= age * 86400;
    return (
      (!query ||
        (story.dataset.title || "").toLowerCase().includes(query) ||
        (story.dataset.source || "").toLowerCase().includes(query) ||
        (story.dataset.description || "").toLowerCase().includes(query)) &&
      (!kindFilter.value || story.dataset.kind === kindFilter.value) &&
      (!sourceFilter.value || story.dataset.source === sourceFilter.value) &&
      ageMatch
    );
  };

  const columns = [...document.querySelectorAll(".column")].map((column) => {
    const stories = [...column.querySelectorAll(".story")];
    const button = column.querySelector("[data-load-more]");
    const state = { stories, button, visible: batchSize };
    state.render = () => {
      const filtered = state.stories.filter(matches);
      const visibleStories = new Set(filtered.slice(0, state.visible));
      state.stories.forEach((story) => {
        story.hidden = !visibleStories.has(story);
      });
      state.button.hidden = filtered.length <= state.visible;
    };
    state.button.addEventListener("click", () => {
      state.visible += batchSize;
      state.render();
      updateCount();
    });
    return state;
  });

  const updateCount = () => {
    totalVisible = document.querySelectorAll(".story:not([hidden])").length;
    updateVisibleCount();
  };
  const renderFilters = () => {
    columns.forEach((column) => {
      column.visible = batchSize;
      column.render();
    });
    updateCount();
  };

  [search, kindFilter, sourceFilter, ageFilter].forEach((control) =>
    control.addEventListener("input", renderFilters),
  );
  clearFilters.addEventListener("click", () => {
    search.value = "";
    kindFilter.value = "";
    sourceFilter.value = "";
    ageFilter.value = "";
    renderFilters();
  });
  renderFilters();
  window.setInterval(() => window.location.reload(), feedRefreshInterval);
})();
