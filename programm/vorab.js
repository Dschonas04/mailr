// Nur die mitgelieferte Einrichtungsseite bekommt diese Brücke, haupt.js prüft
// den Absender zusätzlich.
const { contextBridge, ipcRenderer } = require("electron");
if (location.protocol === "file:") {
  contextBridge.exposeInMainWorld("mailr", {
    lesen: () => ipcRenderer.invoke("lesen"),
    speichern: (e) => ipcRenderer.invoke("speichern", e),
  });
}
