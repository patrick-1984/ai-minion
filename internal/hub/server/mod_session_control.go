package server

// sessionControlModuleOrder places the access modules after the REST
// framework (40), whose handler registry they fill. The module of the v0.8
// session-control operations that had this order is gone (v0.34.1); the
// modules after it keep their order.
const sessionControlModuleOrder = 46
