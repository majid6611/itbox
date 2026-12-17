// Gives the app's own sign-in page (a local file) a way to talk to the app.
// The company's chat pages get nothing from here.
const { contextBridge, ipcRenderer } = require('electron')

if (location.protocol === 'file:') {
  contextBridge.exposeInMainWorld('itbox', {
    prefill: () => ipcRenderer.invoke('prefill'),
    signIn: (form) => ipcRenderer.invoke('sign-in', form),
    onCertPrompt: (cb) => ipcRenderer.on('cert-prompt', (_e, cert) => cb(cert)),
    decideCert: (allow) => ipcRenderer.invoke('cert-decision', allow),
  })
}
