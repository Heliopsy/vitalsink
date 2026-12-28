// Pages work without this file. It only adds comfort.
"use strict";

// Ask before a form that says it needs it: <form data-confirm="...">.
document.addEventListener("submit", (e) => {
  const text = e.target.dataset.confirm;
  if (text && !window.confirm(text)) e.preventDefault();
});
