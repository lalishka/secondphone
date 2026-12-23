// The Korean text used to live on the English page.
if (location.hash === '#ko' && document.documentElement.lang === 'en') location.replace('ko/');

for (const button of document.querySelectorAll('[data-copy]')) {
  button.hidden = false;
  const label = button.textContent;
  button.addEventListener('click', async () => {
    const source = document.getElementById(button.dataset.copy);
    try {
      await navigator.clipboard.writeText(source.textContent.trim());
      button.textContent = button.dataset.done;
    } catch {
      getSelection().selectAllChildren(source); // no clipboard access: leave the text selected
      button.textContent = button.dataset.selected;
    }
    setTimeout(() => { button.textContent = label; }, 2500);
  });
}
