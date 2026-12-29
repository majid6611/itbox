// The text Sipnetic (an Android softphone) reads from a QR code to set up an
// account. The format is the one FusionPBX writes for it
// (resources/templates/provision/sipnetic): dt=0 is UDP, and a ";" inside a
// value is doubled.
export function sipneticQr(server: string, number: string, password: string, name: string): string {
  const v = (s: string) => s.replaceAll(';', ';;')
  return (
    `d=${v(server)};u=${v(number)};p=${v(password)};n=${v(name)};au=${v(number)};` +
    `R=1;dt=0;op=${v(server)}:5060;exp=120;vm=*97;`
  )
}
