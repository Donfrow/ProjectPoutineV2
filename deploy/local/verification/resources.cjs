'use strict';
const namespace='projectpoutine-v2';
const name='switch-verifier';
const labels={'app.kubernetes.io/managed-by':name};
const metadata=name=>({name,namespace,labels});
const selector=role=>({matchLabels:{verifier:role}});
const volume={name:'exchange',persistentVolumeClaim:{claimName:name}};
const postgres={podSelector:{matchLabels:{'app.kubernetes.io/name':'postgres'}}};
const dns={namespaceSelector:{matchLabels:{'kubernetes.io/metadata.name':'kube-system'}},
 podSelector:{matchLabels:{'k8s-app':'kube-dns'}}};
function deployment(role,image){
 const worker=role==='worker';
 const container={name:role,image,imagePullPolicy:'Never',
  securityContext:{readOnlyRootFilesystem:true,allowPrivilegeEscalation:false,capabilities:{drop:['ALL']}},
  resources:{requests:{cpu:'10m',memory:'32Mi'},limits:{cpu:'1',memory:'384Mi'}},
  volumeMounts:[{name:'exchange',mountPath:'/exchange',readOnly:worker},{name:'tmp',mountPath:'/tmp'}],
  readinessProbe:{exec:{command:worker?['sh','-ec','test -n "$(find /tmp/ready -mmin -2)"']:['test','-S','/exchange/verify.sock']},periodSeconds:5}};
 if(worker) container.env=[{name:'PGPASSWORD',valueFrom:{secretKeyRef:{name,key:'password'}}}];
 return {apiVersion:'apps/v1',kind:'Deployment',metadata:metadata(name+'-'+role),
  spec:{replicas:1,strategy:{type:'Recreate'},selector:selector(role),template:{
   metadata:{labels:{...labels,...selector(role).matchLabels}},
   spec:{automountServiceAccountToken:false,enableServiceLinks:false,
    securityContext:{runAsNonRoot:true,runAsUser:65532,runAsGroup:65532,fsGroup:65532,seccompProfile:{type:'RuntimeDefault'}},
    containers:[container],volumes:[volume,{name:'tmp',emptyDir:{medium:'Memory',sizeLimit:'64Mi'}}]}}}};
}
module.exports=(images={})=>({apiVersion:'v1',kind:'List',items:[
 {apiVersion:'v1',kind:'PersistentVolumeClaim',metadata:metadata(name),
  spec:{storageClassName:'local-path',accessModes:['ReadWriteOnce'],resources:{requests:{storage:'16Mi'}}}},
 ...['engine','worker','database'].map(role=>({apiVersion:'networking.k8s.io/v1',kind:'NetworkPolicy',
  metadata:metadata(name+'-'+role),spec:role==='database'?
  {...postgres,policyTypes:['Ingress'],ingress:[{from:[{podSelector:selector('worker')}],ports:[{port:5432}]}]}:
  {podSelector:selector(role),policyTypes:['Ingress','Egress'],ingress:[],
   egress:role==='engine'?[]:[{to:[postgres],ports:[{port:5432}]},
    {to:[dns],ports:[{port:53,protocol:'UDP'},{port:53,protocol:'TCP'}]}]}})),
 deployment('engine',images.engine),deployment('worker',images.worker)
]});
