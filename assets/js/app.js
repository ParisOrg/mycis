import "basecoat-css/basecoat";
import "basecoat-css/sidebar";
import "basecoat-css/dropdown-menu";
import "basecoat-css/toast";

function bindSidebarTriggers() {
  const sidebar = document.querySelector("#sidebar");
  const triggers = [...document.querySelectorAll("[data-sidebar-trigger]")];

  if (!sidebar || triggers.length === 0) {
    return;
  }

  triggers.forEach((trigger) => {
    trigger.addEventListener("click", () => {
      if (typeof sidebar.toggle === "function") {
        sidebar.toggle();
      }
    });
  });
}

function bindThemeSwitchers() {
  document.querySelectorAll(".theme-switcher").forEach((button) => {
    button.addEventListener("click", () => {
      window.basecoat?.theme?.toggle();
    });
  });
}

function bindDialogs() {
  const dialogs = [...document.querySelectorAll("dialog[data-dialog-auto-open], dialog[id]")];
  if (dialogs.length === 0) {
    return;
  }

  const openDialog = (dialog) => {
    if (!dialog || dialog.open || typeof dialog.showModal !== "function") {
      return;
    }
    dialog.showModal();
  };

  const closeDialog = (dialog) => {
    if (!dialog || !dialog.open) {
      return;
    }
    dialog.close();
  };

  document.querySelectorAll("[data-dialog-open]").forEach((trigger) => {
    trigger.addEventListener("click", () => {
      openDialog(document.getElementById(trigger.dataset.dialogOpen));
    });
  });

  dialogs.forEach((dialog) => {
    if (dialog.dataset.dialogAutoOpen === "true") {
      openDialog(dialog);
    }

    dialog.addEventListener("click", (event) => {
      if (event.target === dialog) {
        closeDialog(dialog);
      }
    });
  });
}

function bindEditUserTriggers() {
  const dialog = document.getElementById("edit-user-dialog");
  if (!dialog) {
    return;
  }

  const fields = {
    userID: dialog.querySelector("#edit-user-id"),
    hiddenEmail: dialog.querySelector("#edit-user-email-hidden"),
    name: dialog.querySelector("#edit-user-name"),
    email: dialog.querySelector("#edit-user-email"),
    role: dialog.querySelector("#edit-user-role"),
    password: dialog.querySelector("#edit-user-password"),
  };

  document.querySelectorAll("[data-edit-user-trigger]").forEach((trigger) => {
    trigger.addEventListener("click", () => {
      if (fields.userID) fields.userID.value = trigger.dataset.userId || "";
      if (fields.hiddenEmail) fields.hiddenEmail.value = trigger.dataset.userEmail || "";
      if (fields.name) fields.name.value = trigger.dataset.userName || "";
      if (fields.email) fields.email.value = trigger.dataset.userEmail || "";
      if (fields.role) fields.role.value = trigger.dataset.userRole || "";
      if (fields.password) fields.password.value = "";
    });
  });
}

function countSelected(checkboxes) {
  let selected = 0;
  for (const checkbox of checkboxes) {
    if (checkbox.checked) {
      selected += 1;
    }
  }
  return selected;
}

function syncBulkState(checkboxes, toggle, countNode, bar) {
  const selected = countSelected(checkboxes);

  if (countNode) {
    countNode.textContent = `${selected} selected`;
  }
  if (bar) {
    bar.classList.toggle("bulk-bar--visible", selected > 0);
  }
  if (toggle) {
    toggle.checked = selected > 0 && selected === checkboxes.length;
    toggle.indeterminate = selected > 0 && selected < checkboxes.length;
  }
}

function bindBulkSelection(form, checkboxes, toggle, countNode, bar) {
  const refreshBulkState = () => {
    syncBulkState(checkboxes, toggle, countNode, bar);
  };

  if (toggle) {
    toggle.addEventListener("change", () => {
      checkboxes.forEach((checkbox) => {
        checkbox.checked = toggle.checked;
      });
      refreshBulkState();
    });
  }

  form.addEventListener("change", (event) => {
    if (event.target.matches("input[type='checkbox'][name='item_ids']")) {
      refreshBulkState();
    }
  });

  const clearButton = form.querySelector("[data-bulk-clear]");
  if (clearButton) {
    clearButton.addEventListener("click", () => {
      checkboxes.forEach((checkbox) => {
        checkbox.checked = false;
      });
      refreshBulkState();
    });
  }

  refreshBulkState();
}

function bindBulkSubmit(form) {
  const actionInput = form.querySelector('input[name="action"]');
  const actionFields = [...form.querySelectorAll("[data-bulk-action]")];
  let lastChanged = null;

  actionFields.forEach((field) => {
    field.addEventListener("change", () => {
      lastChanged = field;
      if (field.value) {
        actionFields.forEach((other) => {
          if (other !== field) {
            other.value = "";
          }
        });
      }
    });
  });

  form.addEventListener("submit", (event) => {
    const activeField =
      lastChanged && lastChanged.value
        ? lastChanged
        : actionFields.find((field) => field.value);

    if (!activeField || !actionInput) {
      event.preventDefault();
      return;
    }

    actionInput.value = activeField.dataset.bulkAction;
    const hiddenField = form.querySelector(`input[name="${activeField.dataset.bulkField}"]`);
    if (hiddenField) {
      hiddenField.value = activeField.value;
    }
  });
}

function bindBulkForms() {
  const bulkForms = document.querySelectorAll("[data-bulk-form]");
  bulkForms.forEach((form) => {
    const bar = form.querySelector("[data-bulk-bar]");
    const checkboxes = [...form.querySelectorAll("input[type='checkbox'][name='item_ids']")];
    const toggle = form.querySelector("[data-select-all]");
    const countNode = form.querySelector("[data-selected-count]");

    bindBulkSelection(form, checkboxes, toggle, countNode, bar);
    bindBulkSubmit(form);
  });
}

function bindDateRangeSync() {
  document.querySelectorAll("[data-date-sync]").forEach((field) => {
    const target = document.querySelector(field.dataset.dateSync);
    if (!target) {
      return;
    }
    const syncMin = () => {
      target.min = field.value;
    };
    field.addEventListener("change", syncMin);
    syncMin();
  });
}

function ready() {
  bindSidebarTriggers();
  bindThemeSwitchers();
  bindDialogs();
  bindEditUserTriggers();
  bindBulkForms();
  bindDateRangeSync();
}

document.addEventListener("DOMContentLoaded", ready);
