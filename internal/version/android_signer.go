package version

// AndroidSigningCertSHA256 is the SHA-256 (lower-case hex) of the DER
// encoding of the release certificate that signs the Android Worker and the
// Android controller (android/signing-cert.sha256; a test keeps the two
// equal). The Hub puts it into the dedicated-device provisioning QR code, so
// Android accepts only a controller signed with it, and the controller
// accepts only a Worker signed with it.
const AndroidSigningCertSHA256 = "569c16bc870b076f5d5257883930163e9e3c6f95d5027c1214f813dbc695121f"
