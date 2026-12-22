// The OS may hand out a port that fetch refuses ("bad port", e.g. 6697), so ask again.
const blocked=new Set([1719,1720,1723,2049,3659,4045,4190,5060,5061,6000,6566,6665,6666,6667,6668,6669,6679,6697,10080]);
export async function listen(server){
  for(;;){
    await new Promise(k=>server.listen(0,'127.0.0.1',k));
    if(!blocked.has(server.address().port))return 'http://127.0.0.1:'+server.address().port;
    await new Promise(k=>server.close(k));
  }
}
