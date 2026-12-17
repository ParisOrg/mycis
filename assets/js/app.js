import "basecoat-css/basecoat";
import "basecoat-css/sidebar";
import "basecoat-css/dropdown-menu";
import "basecoat-css/toast";
import flatpickr from "flatpickr";

function bindSidebarTriggers() {
  const sidebar = document.querySelector("#sidebar");
  const triggers = [...document.querySelectorAll("[data-sidebar-trigger]")];

  if (!sidebar || triggers.length === 0) {
    return;
  }

  const syncExpandedState = () => {
    const expanded = sidebar.getAttribute("aria-hidden") !== "true";
    triggers.forEach((trigger) => {
      trigger.setAttribute("aria-expanded", expanded ? "true" : "false");
    });
  };

  triggers.forEach((trigger) => {
    trigger.addEventListener("click", () => {
      document.dispatchEvent(new CustomEvent("basecoat:sidebar", { detail: { id: "sidebar" } }));
    });
  });

  const observer = new MutationObserver(syncExpandedState);
  observer.observe(sidebar, {
    attributes: true,
    attributeFilter: ["aria-hidden"],
  });

  syncExpandedState();
}

function bindThemeSwitchers() {
  document.querySelectorAll(".theme-switcher").forEach((button) => {
    button.addEventListener("click", () => {
      document.dispatchEvent(new CustomEvent("basecoat:theme", { detail: { mode: "toggle" } }));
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
  return checkboxes.filter((checkbox) => checkbox.checked).length;
}

function isVisibleCheckbox(checkbox) {
  return checkbox.getClientRects().length > 0;
}

function syncBulkCheckboxAvailability(checkboxes) {
  checkboxes.forEach((checkbox) => {
    checkbox.disabled = !isVisibleCheckbox(checkbox);
  });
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
  const activeCheckboxes = () => checkboxes.filter((checkbox) => !checkbox.disabled);
  const refreshBulkState = () => {
    syncBulkCheckboxAvailability(checkboxes);
    syncBulkState(activeCheckboxes(), toggle, countNode, bar);
  };

  if (toggle) {
    toggle.addEventListener("change", () => {
      checkboxes.forEach((checkbox) => {
        checkbox.checked = toggle.checked;
      });
      refreshBulkState();
    });
  }

  checkboxes.forEach((checkbox) => {
    checkbox.addEventListener("change", () => {
      checkboxes.forEach((other) => {
        if (other !== checkbox && other.value === checkbox.value) {
          other.checked = checkbox.checked;
        }
      });
      refreshBulkState();
    });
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

  window.addEventListener("resize", refreshBulkState);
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
            if (other._flatpickr) {
              other._flatpickr.clear();
            }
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

function bindDatePickers() {
  const dateFields = document.querySelectorAll("[data-flatpickr]");
  if (dateFields.length === 0) return;

  const commonConfig = {
    dateFormat: "Y-m-d",
    allowInput: true,
  };

  dateFields.forEach((field) => {
    const fp = flatpickr(field, { ...commonConfig });

    if (field.dataset.flatpickrSync) {
      const syncTarget = document.querySelector(field.dataset.flatpickrSync);
      if (syncTarget) {
        fp.set("onChange", (selectedDates) => {
          if (selectedDates[0]) {
            const syncPicker = syncTarget._flatpickr;
            if (syncPicker) {
              syncPicker.set("minDate", selectedDates[0]);
            }
          }
        });
      }
    }
  });
}

function ready() {
  bindSidebarTriggers();
  bindThemeSwitchers();
  bindDialogs();
  bindEditUserTriggers();
  bindBulkForms();
  bindDatePickers();
}

document.addEventListener("DOMContentLoaded", ready);
