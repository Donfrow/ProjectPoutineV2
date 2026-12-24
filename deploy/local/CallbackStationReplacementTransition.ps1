function Get-CallbackStationReplacementTransition([string] $Scope) {
    $originalTenant = 'f5bbc6f9-e004-477e-8953-0788632f00cc'
    $secondTenant = 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
    $thirdTenant = '8bf73100-da1c-4427-9864-1129c14bb619'
    $fourthTenant = '67349c79-87c7-431d-bf04-d27844c603d7'
    $fifthTenant = 'f917bb00-4b49-41b2-9547-d00e0c2d394f'
    $sixthTenant = '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd'
    $seventhTenant = 'a6506e23-9ce8-4842-aa44-740ebe9198f4'
    $eighthTenant = '65f559ed-c2f0-48bb-843a-def14bafee2f'
    $ninthTenant = '3056064b-320d-45b2-a918-5678790372e4'
    $tenthTenant = 'b35b6261-d985-46a3-986e-54db1912cbc8'
    $eleventhTenant = '02f4f2c2-e127-4db6-b809-b19752288857'
    $twelfthTenant = 'c8c8aeac-9827-4370-82ad-925944d740a8'
    $thirteenthTenant = 'f381ea77-909e-4e73-a975-32107cfbbfa0'
    $fourteenthTenant = '2ea819eb-18aa-4b44-9167-0b0a26412452'
    $fifteenthTenant = '7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791'
    $sixteenthTenant = '2782439f-0041-47ea-9384-a5c9917efeb5'
    $seventeenthTenant = 'a5842a37-8976-43c3-958a-863b1cfdba86'
    $eighteenthTenant = '7b6416af-d990-4052-a2c2-e1312a18bcad'
    if ($Scope -ceq '332dec13bf') {
        return [pscustomobject]@{
            priorScope='332dec13ae'
            readyAction='third-scope-platform-ready'
            tenant=$secondTenant
            retiredTenants=@($originalTenant,$secondTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql')
            queue='8a83c5ea-8159-460d-9e16-953b8ad9182b'
            binding='da802946-869b-4b0d-a1df-77c167a1cc32'
            platformSHA='fec4e9f7f9430d28f94ee7d3408965dcdae3e2e0ec8e6ff71a836359385ca34a'
            bootstrap='callback-station-bootstrap-f0a684de4f'
            delivery='callback-station-delivery-6e6a37e10f'
            bootstrapSecretUID='7a1e792e-c6fc-4af0-8096-fbeccfa0c5e1'
            deliverySecretUID='cafeaac1-7a19-4405-8f33-1e35e6f004c0'
            bootstrapRootUID='a16b9694-b21c-4efb-ae99-8b9bc49a2dc1'
            deliveryRootUID='ea509283-fcdf-457f-bb75-aa20fbbc3653'
        }
    }
    if ($Scope -ceq '332dec13c0') {
        return [pscustomobject]@{
            priorScope='332dec13bf'
            readyAction='fourth-scope-platform-ready'
            tenant=$thirdTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql')
            queue='0e4965da-5b82-48e6-ad93-4d993b67ee6b'
            binding='8c3b3fda-e91c-4a3b-87fc-51b8ffcf89d6'
            platformSHA='2228df2876774285ca9fed7c7a79a731d86f713321c9640179057babda6f45c5'
            bootstrap='callback-station-bootstrap-d27c9f8792'
            delivery='callback-station-delivery-721e6e49ed'
            bootstrapSecretUID='d0755f39-caec-4e82-aa7b-c050c0cd5961'
            deliverySecretUID='1de3c922-8ac5-4db2-a282-5e9e7504c849'
            bootstrapRootUID='ff2740d9-d60a-4bb4-8b8a-efa5955b16fe'
            deliveryRootUID='5bd9f33c-e45a-4c40-bd4d-e8b86aa190db'
        }
    }
    if ($Scope -ceq '332dec13d1') {
        return [pscustomobject]@{
            priorScope='332dec13c0'
            readyAction='fifth-scope-platform-ready'
            tenant=$fourthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql')
            queue='c7343f42-a584-438c-a5a8-b70559875dd6'
            binding='2d766de5-a713-4457-9fe3-85eb661f8bc4'
            platformSHA='90020dbd2b09a899875bc1780cdf2177d5bf2b449b75ccf55dcbaba86774d177'
            bootstrap='callback-station-bootstrap-d73b140d4a'
            delivery='callback-station-delivery-16e727cce9'
            bootstrapSecretUID='2fa8bbf4-bbc5-42bb-88ba-4da633687c1a'
            deliverySecretUID='648af84c-83a3-4210-a957-1ec6fd37c782'
            bootstrapRootUID='c359dd94-fc4a-4ceb-b92b-5d7a8ec03730'
            deliveryRootUID='c07ad3f8-3406-4db0-bf99-e723cd82ca0a'
        }
    }
    if ($Scope -ceq '332dec13e2') {
        return [pscustomobject]@{
            priorScope='332dec13d1'
            readyAction='sixth-scope-platform-ready'
            tenant=$fifthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql')
            queue='a349baa4-ea1d-4071-a7ef-c16071fa3e6f'
            binding='99f886e1-f162-4782-b238-05d2084482af'
            platformSHA='2824adcf26cba7a8d91ed72e4db9bc39f70021dc2a58d101965a74f8566d5530'
            bootstrap='callback-station-bootstrap-9668ef2267'
            delivery='callback-station-delivery-b820dbc97d'
            bootstrapSecretUID='2a64a5b7-4259-434a-a40d-c52ab0a49d65'
            deliverySecretUID='44637b52-0a7e-4fcd-bc69-a0a0a92343ff'
            bootstrapRootUID='057ebb18-327c-46ac-9783-1472ece6ddc3'
            deliveryRootUID='3cf6070b-b2f7-48eb-a627-f938d0b34487'
        }
    }
    if ($Scope -ceq '332dec13f3') {
        return [pscustomobject]@{
            priorScope='332dec13e2'
            readyAction='seventh-scope-platform-ready'
            tenant=$sixthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql')
            queue='8622d1a1-97f7-417a-b832-cafcebae5176'
            binding='9cc711c2-29b6-43d1-a412-e1c86bc832e6'
            platformSHA='671c819b4ca98556406f9905431f17eaa64daaec50bcdbacb20f58ad168f742c'
            bootstrap='callback-station-bootstrap-7be20e4551'
            delivery='callback-station-delivery-74ba2d1951'
            bootstrapSecretUID='db1fe71c-9c24-455e-99d4-d3c3a3cb7099'
            deliverySecretUID='658dba4e-5136-4d72-b560-ffba71fd40b5'
            bootstrapRootUID='c82c5f4c-1f01-4bb3-9eaf-57f375b2ea58'
            deliveryRootUID='41cfdc88-8802-44ff-b120-ba2264ffcc1d'
        }
    }
    if ($Scope -ceq '332dec13f4') {
        return [pscustomobject]@{
            priorScope='332dec13f3'
            readyAction='eighth-scope-platform-ready'
            tenant=$seventhTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql')
            queue='87155bf2-d923-4b5a-9714-f81d69123b1a'
            binding='0e50babf-6c09-44fb-8ee0-8df68ccb1857'
            platformSHA='f71fb1eda330f67f88f5a9c23cbb680b6af323f0921d4f88fc5dc428260d8d35'
            bootstrap='callback-station-bootstrap-fbb0ddae41'
            delivery='callback-station-delivery-c78f8c4670'
            bootstrapSecretUID='87f71977-f2e0-45ff-b683-d18c2f01724c'
            deliverySecretUID='86e6ffd9-1236-44ad-95ee-00ee8c84cd95'
            bootstrapRootUID='2ea3e012-e067-4bf4-8718-8d619e8f863a'
            deliveryRootUID='63c4c40c-5eb8-4649-8e8c-3a3499e2068e'
        }
    }
    if ($Scope -ceq '332dec13f5') {
        return [pscustomobject]@{
            priorScope='332dec13f4'
            readyAction='ninth-scope-platform-ready'
            tenant=$eighthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql')
            queue='0466359e-4ff4-4f2d-8ec7-1595b00f1dd5'
            binding='1116e30c-9ae3-4d40-bbf8-e97d1cf0c15a'
            platformSHA='5a094b77ef98ee41ea0b11d9158edf326a0e8bc02ebd6733eb128afe95914675'
            bootstrap='callback-station-bootstrap-c393b2655c'
            delivery='callback-station-delivery-3fd2012090'
            bootstrapSecretUID='7301ce5e-b129-47a2-bcea-e8ca648ee916'
            deliverySecretUID='89141953-e91f-417b-9416-96eb3a39a7a9'
            bootstrapRootUID='cbea2090-bb71-486e-8c32-abffa030a5c2'
            deliveryRootUID='1a11f204-59fb-4bb1-ac55-72dc6c78f9ca'
        }
    }
    if ($Scope -ceq '332dec13f6') {
        return [pscustomobject]@{
            priorScope='332dec13f5'
            readyAction='tenth-scope-platform-ready'
            tenant=$ninthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql')
            queue='1914d44d-16ec-4b9a-8574-0b0e9f5daac8'
            binding='8e3fe81b-5b7e-4442-88cb-e7cd93c1fe64'
            platformSHA='b0dcdfad44dce24ad1a5a5d9e5e0f0883f7eb4b1746e8e7ba982575827a53196'
            bootstrap='callback-station-bootstrap-38b1de2eaf'
            delivery='callback-station-delivery-019c047e37'
            bootstrapSecretUID='a0b13619-aaad-4f80-b449-ce97dbbb90f0'
            deliverySecretUID='c14cda4e-273f-4ae3-9831-488ae24aa60b'
            bootstrapRootUID='9b92e2cd-61b3-4eb9-b0bf-e924af4eb013'
            deliveryRootUID='8abdd200-0646-4fd3-91e9-534da6637f55'
        }
    }
    if ($Scope -ceq '332dec13f7') {
        return [pscustomobject]@{
            priorScope='332dec13f6'
            readyAction='eleventh-scope-platform-ready'
            tenant=$tenthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql')
            queue='19b388f5-d8bb-412f-91df-aa7ba448011b'
            binding='0a0b53ed-425d-46fb-abd9-dcbb29397922'
            platformSHA='99318c1568c1aea7a97f60a8209762ab723407b946d8f899d4e217cf0b3577c3'
            bootstrap='callback-station-bootstrap-7d3ef0a45a'
            delivery='callback-station-delivery-bb4b378b30'
            bootstrapSecretUID='d6563d9b-3ecc-4127-b86e-82645f5f330c'
            deliverySecretUID='fc027c3a-3fc9-487a-86bb-e5d06f52d74c'
            bootstrapRootUID='7e6ff115-1c7c-4c82-bd10-e9adc53d511f'
            deliveryRootUID='6e1a5c3b-f787-4388-b027-c5edb1d320fa'
        }
    }
    if ($Scope -ceq '332dec13f8') {
        return [pscustomobject]@{
            priorScope='332dec13f7'
            readyAction='twelfth-scope-platform-ready'
            tenant=$eleventhTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql')
            queue='d7f9487d-fdad-4c5a-a992-6c345ea4104e'
            binding='0b8ff675-7146-469a-82e4-5ca0253d6b12'
            platformSHA='1b2d4cd0c3ad917800bbb3aa97a976d57946acce6d2e3d4f706396f3f256fb7c'
            bootstrap='callback-station-bootstrap-6840d593e2'
            delivery='callback-station-delivery-79b332fbed'
            bootstrapSecretUID='22dde241-61b0-460d-a995-3b314f2eeea6'
            deliverySecretUID='9bc45fa6-7ca3-465c-88a8-e766852577cd'
            bootstrapRootUID='abe0447c-53f7-4359-a37d-04536fa57392'
            deliveryRootUID='968d61ff-e693-4392-a329-576f5ee0f9bd'
        }
    }
    if ($Scope -ceq '332dec13f9') {
        return [pscustomobject]@{
            priorScope='332dec13f8'
            readyAction='thirteenth-scope-platform-ready'
            tenant=$twelfthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant,$twelfthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql','Read-CallbackStationThirteenthPredecessor.sql')
            queue='28fcc411-124f-4543-960d-7c0b75b5051f'
            binding='9d6948cc-99c5-4593-ac22-35a9ba051150'
            platformSHA='44ddda2f06542c1d2b5c892b5dc368754ece5eb230225f9b23e3bbdf27826e0f'
            bootstrap='callback-station-bootstrap-d66a1a0380'
            delivery='callback-station-delivery-b64c3184d6'
            bootstrapSecretUID='7f6212d0-ecc2-417d-b200-3266ca6a4cd4'
            deliverySecretUID='c58ff298-0cd1-4720-9228-5394e99d6f0f'
            bootstrapRootUID='ab56e460-5ed8-4b3b-bbfa-6897f4a1f7c0'
            deliveryRootUID='9a7559f6-2a51-49eb-a388-390a3359cabb'
        }
    }
    if ($Scope -ceq '332dec13fa') {
        return [pscustomobject]@{
            priorScope='332dec13f9'
            readyAction='fourteenth-scope-platform-ready'
            tenant=$thirteenthTenant
            retiredTenants=@($originalTenant,$secondTenant,$thirdTenant,$fourthTenant,$fifthTenant,$sixthTenant,$seventhTenant,$eighthTenant,$ninthTenant,$tenthTenant,$eleventhTenant,$twelfthTenant,$thirteenthTenant)
            historyFiles=@('Read-CallbackStationThirdPredecessors.sql','Read-CallbackStationFourthPredecessor.sql',
                'Read-CallbackStationFifthPredecessor.sql','Read-CallbackStationSixthPredecessor.sql',
                'Read-CallbackStationSeventhPredecessor.sql','Read-CallbackStationEighthPredecessor.sql',
                'Read-CallbackStationNinthPredecessor.sql','Read-CallbackStationTenthPredecessor.sql','Read-CallbackStationEleventhPredecessor.sql',
                'Read-CallbackStationTwelfthPredecessor.sql','Read-CallbackStationThirteenthPredecessor.sql','Read-CallbackStationFourteenthPredecessor.sql')
            queue='a253eec4-efce-4778-982a-7ecf277576e1'
            binding='eeabe93b-8a29-4ea4-a952-c08ed8ce56ed'
            platformSHA='d4fbde994f63d90e2ab68c84e6354741dc9ae5a6f04b23b12717df2084163cad'
            bootstrap='callback-station-bootstrap-f80cb51acd'
            delivery='callback-station-delivery-2a69a1267a'
            bootstrapSecretUID='77879953-6d31-449d-b5c4-b35cce28182d'
            deliverySecretUID='c8022015-f8d5-45fe-9e02-073b8513198b'
            bootstrapRootUID='08e0e989-6881-4c2c-88b0-cffbbaf0cf22'
            deliveryRootUID='594c621c-594b-4342-b3d4-56425bbc3534'
        }
    }
    if ($Scope -ceq '332dec13fb') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fa'
        return [pscustomobject]@{
            priorScope='332dec13fa'
            readyAction='fifteenth-scope-platform-ready'
            tenant=$fourteenthTenant
            retiredTenants=$previous.retiredTenants + $fourteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationFifteenthPredecessor.sql'
            queue='84bb1cdd-36dd-4213-a6dc-22f060616653'
            binding='87333b4f-d078-49e3-ad01-8d0c2eaef7eb'
            platformSHA='c0815b230d29b37d85cc92f4523262e0c4d837c54628f6069a79d0bca005c4e1'
            bootstrap='callback-station-bootstrap-a1ba07d601'
            delivery='callback-station-delivery-3fa2f13d1d'
            bootstrapSecretUID='0454c30d-37c1-4a9f-b33f-78f1b38dc148'
            deliverySecretUID='2dcf05e9-f3ee-4a43-8e77-66608135870b'
            bootstrapRootUID='805ce633-4b37-4074-a3dc-2dc71e6e75f3'
            deliveryRootUID='e73430bc-f928-4796-afc2-7f04870eaea7'
        }
    }
    if ($Scope -ceq '332dec13fc') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fb'
        return [pscustomobject]@{
            priorScope='332dec13fb'
            readyAction='sixteenth-scope-platform-ready'
            tenant=$fifteenthTenant
            retiredTenants=$previous.retiredTenants + $fifteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationSixteenthPredecessor.sql'
            queue='aa7c16e8-735b-48fe-a930-be7c8b1dfc49'
            binding='ffe77a52-0b57-40fd-8b82-0d42a6d8ddfc'
            platformSHA='0f12c7dbd2396b1fd8f4ce403e24e8a934ed098956ef35a9bbb38dfa23fd95b4'
            bootstrap='callback-station-bootstrap-30cb1d07aa'
            delivery='callback-station-delivery-6dda414333'
            bootstrapSecretUID='75f6f037-ff2f-4d6a-91ab-03fd055e6218'
            deliverySecretUID='3861b9cb-c98a-4ad4-9a2c-c0a385a4e41e'
            bootstrapRootUID='6f0db893-e487-40f9-a4a0-b47418cc0ba3'
            deliveryRootUID='856623b1-2f0f-407c-a757-e3d45b687b61'
        }
    }
    if ($Scope -ceq '332dec13fd') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fc'
        return [pscustomobject]@{
            priorScope='332dec13fc'
            readyAction='seventeenth-scope-platform-ready'
            tenant=$sixteenthTenant
            retiredTenants=$previous.retiredTenants + $sixteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationSeventeenthPredecessor.sql'
            queue='1b8ee946-76d8-4483-88aa-2dace7932b59'
            binding='7d9fe961-d781-4af6-a20d-c2336e44a267'
            platformSHA='1a882fa96c3c42ad59f39fef290032e4c622c2a6beb700e9fb6a1a0b92f72c5a'
            bootstrap='callback-station-bootstrap-0c8ebfcf75'
            delivery='callback-station-delivery-e4f6421250'
            bootstrapSecretUID='55f0ce1c-b3ac-498f-8246-32c7692b1ee5'
            deliverySecretUID='cd68f8c3-7df4-4336-b631-3aed09936ed8'
            bootstrapRootUID='9cf52658-6862-4207-9b0c-ed86241fabaa'
            deliveryRootUID='1b8cd9a4-b14f-4378-9a31-14972a43eb90'
        }
    }
    if ($Scope -ceq '332dec13fe') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fd'
        return [pscustomobject]@{
            priorScope='332dec13fd'
            readyAction='eighteenth-scope-platform-ready'
            tenant=$seventeenthTenant
            retiredTenants=$previous.retiredTenants + $seventeenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationEighteenthPredecessor.sql'
            queue='7fc32426-a28d-4a3a-af38-ddbc7c7725cc'
            binding='b5714c08-fdb3-45f0-9b26-153490964e92'
            platformSHA='384f48a781bc407e27722bb0f12b649eafac6ad5292f3a2f33fef7266356850d'
            bootstrap='callback-station-bootstrap-bbce831df4'
            delivery='callback-station-delivery-702bb1c732'
            bootstrapSecretUID='baaffcd5-8842-4cd2-9f38-fb13137475c0'
            deliverySecretUID='c73bd02a-cea2-4667-9d2c-b8d5f4f6c7d7'
            bootstrapRootUID='795cf7fd-77b2-4cf3-b1a9-5d5a43acaeb5'
            deliveryRootUID='4fa232e8-cdb4-46d1-9734-90fcd9fd1441'
        }
    }
    if ($Scope -ceq '332dec13ff') {
        $previous = Get-CallbackStationReplacementTransition '332dec13fe'
        return [pscustomobject]@{
            priorScope='332dec13fe'
            readyAction='nineteenth-scope-platform-ready'
            tenant=$eighteenthTenant
            retiredTenants=$previous.retiredTenants + $eighteenthTenant
            historyFiles=$previous.historyFiles + 'Read-CallbackStationNineteenthPredecessor.sql'
            queue='4b9add8d-a88f-45c8-b39d-ad54d8ec568b'
            binding='08f0bc49-b99c-42a0-b0a6-245a9c7eaeb4'
            platformSHA='d7701b8c79c7064de050be7d3a12a175d13828e45c75a513d46c1f30d529c0a0'
            bootstrap='callback-station-bootstrap-cde20282d4'
            delivery='callback-station-delivery-393b4e8f33'
            bootstrapSecretUID='68e264f2-1482-406f-9212-4b19866ef77b'
            deliverySecretUID='1c34860f-1258-4b3c-9341-ee194fde7ca5'
            bootstrapRootUID='0c50ed2f-5882-436b-9cd4-daa65c07fb4b'
            deliveryRootUID='c35e68b4-f230-4f68-886c-fa28ae5a3e5e'
        }
    }
    if ($Scope -ceq '333dec1601') {
        $previous = Get-CallbackStationReplacementTransition '332dec13ff'
        return [pscustomobject]@{
            priorScope='332dec13ff'
            readyAction='manual-333-platform-ready'
            tenant='f11a134e-a45b-4e7c-b30e-dd50bade68f1'
            retiredTenants=$previous.retiredTenants + 'f11a134e-a45b-4e7c-b30e-dd50bade68f1'
            historyFiles=$previous.historyFiles + 'Read-Callback333ManualPredecessor.sql'
            queue='cda53601-c658-4b06-a338-09e974c021f0'
            binding='bb9729d1-90c0-41cf-9f73-5001611a58ae'
            platformSHA='3066ec7ffa0c810034b893466a9796b6ee7ebbfad2d58a191ac163de41e9c265'
            bootstrap='callback-station-bootstrap-ec8238f4ae'
            delivery='callback-station-delivery-c3f479490f'
            bootstrapSecretUID='715f0531-28e2-4b8b-9468-025bd836ca2a'
            deliverySecretUID='67820f9b-5444-4c30-8874-2f1379524a90'
            bootstrapRootUID='9a9e9fd1-3223-49d8-b47c-270c409774e4'
            deliveryRootUID='5af73efa-6da9-4205-9a9f-e72042447f76'
        }
    }
    if ($Scope -ceq '333dec1602') {
        $previous = Get-CallbackStationReplacementTransition '333dec1601'
        return [pscustomobject]@{
            priorScope='333dec1601'
            readyAction='manual-333-retry-platform-ready'
            tenant='4a2495a6-a6a1-4d3d-9015-582e245dfd47'
            retiredTenants=$previous.retiredTenants + '4a2495a6-a6a1-4d3d-9015-582e245dfd47'
            historyFiles=$previous.historyFiles + 'Read-Callback333ManualFailedPredecessor.sql'
            queue='77b1273a-89be-4ecc-91a3-1bc90167a058'
            binding='8e80eb1d-e619-45e3-951e-ddcef2c8cd35'
            platformSHA='55c5a9f82ab2c928443edb91433b79e1ff4f866da95119198207696df2cb67eb'
            bootstrap='callback-station-bootstrap-c3f151d356'
            delivery='callback-station-delivery-0b884427df'
            bootstrapSecretUID='0055e04a-cb37-4205-a400-82b560baa159'
            deliverySecretUID='e16ed616-b58d-4c42-af56-43336365febd'
            bootstrapRootUID='3cf95bcf-25e8-4d21-bffc-1880dca29079'
            deliveryRootUID='b63c600f-6fec-4f2d-87cb-bb2d3f3755f9'
            acceptanceSecretUID='17ac5e8c-4a53-4545-bb16-03875e52ca6f'
        }
    }
    if ($Scope -ceq '333dec1603') {
        $previous = Get-CallbackStationReplacementTransition '333dec1602'
        return [pscustomobject]@{
            priorScope='333dec1602'
            readyAction='manual-333-next-platform-ready'
            tenant='1248ef6c-2b59-4a36-b496-772549d4ac45'
            queue='2657b2fa-2ca7-47d3-89a5-8284f88a9b9b'
            binding='29a3e4f4-f570-469b-a58c-9297babc6184'
            retiredTenants=$previous.retiredTenants + '1248ef6c-2b59-4a36-b496-772549d4ac45'
            historyFiles=$previous.historyFiles + 'Read-Callback333RecoveredPhysicalPair.sql'
            platformSHA='a574b4cbe98697b2278d3ed7e32d9503b7c9c0db50a7613b77ef787e186efe0c'
            acceptanceSecretUID='af11c1b4-d977-452b-8fef-f4ed184c444a'
        }
    }
    if ($Scope -ceq '333dec1604') {
        $previous = Get-CallbackStationReplacementTransition '333dec1603'
        $identity = Get-Callback333PlatformPreflightIdentity
        return [pscustomobject]@{
            priorScope='333dec1603'
            readyAction='platform-333-preflight-bootstrap-ready'
            tenant='3a02c610-cf7d-4d2e-b376-aef696e5f9fd'
            queue='1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4'
            binding='4d0c3643-2e38-4eb6-aa4d-c51140e3f5ed'
            retiredTenants=$previous.retiredTenants + '3a02c610-cf7d-4d2e-b376-aef696e5f9fd'
            historyFiles=$previous.historyFiles + 'Read-Callback333CompletedManual.sql'
            platformSHA='6089e5e3c66c2944ad34f0739632da68b6ac28f1209611d2b51d44a94e71e374'
            bootstrap='callback-station-bootstrap-970d87e439'
            delivery='callback-station-delivery-c76116beaf'
            bootstrapSecretUID='d962600f-280a-4d5d-89d5-3c8da425efa5'
            deliverySecretUID='835820d2-42f7-44e6-b0ba-4f96b66f9f80'
            bootstrapRootUID='cf147e60-134c-4fde-b725-368560850229'
            deliveryRootUID='a0ba41cf-ae10-4bcb-97f9-2dda5251de5d'
            acceptanceSecretUID=$identity.loginSecretUID
        }
    }
    if ($Scope -ceq '333dec1605') {
        $previous = Get-CallbackStationReplacementTransition '333dec1604'
        $identity = Get-Callback333PlatformPreflightIdentity $Scope
        $prior = Get-Callback333PlatformPreflightIdentity '333dec1604'
        return [pscustomobject]@{
            priorScope='333dec1604'
            readyAction='platform-333-preflight-retry-bootstrap-ready'
            tenant='ca715421-25df-4076-9a3e-359b29984e04'
            queue='21a34ac9-6c4a-42a7-aa71-b940e20beb0c'
            binding='1b4eee28-0d0d-4ea7-ad15-1e3462f3de46'
            retiredTenants=$previous.retiredTenants + 'ca715421-25df-4076-9a3e-359b29984e04'
            historyFiles=$previous.historyFiles
            failedReadyPredecessor=$true
            platformSHA=$prior.closedPlatformTemplateSHA256
            bootstrap=$prior.bootstrap
            delivery=$prior.delivery
            bootstrapSecretUID=$prior.bootstrapCredentialUID
            deliverySecretUID=$prior.deliveryCredentialUID
            bootstrapRootUID=$prior.bootstrapTrustUID
            deliveryRootUID=$prior.deliveryTrustUID
            acceptanceSecretUID=$identity.loginSecretUID
        }
    }
    if ($Scope -cin @('333dec1608','333dec1609','333dec1610','333dec1611')) {
        $prior = if ($Scope -ceq '333dec1611') { Get-Callback333TenthIdentity } elseif ($Scope -ceq '333dec1610') { Get-Callback333NinthIdentity } elseif ($Scope -ceq '333dec1609') { Get-Callback333RetryIdentity } else { Get-Callback333SuccessorIdentity }
        $identity = if ($Scope -ceq '333dec1611') { Get-Callback333EleventhIdentity } elseif ($Scope -ceq '333dec1610') { Get-Callback333TenthIdentity } elseif ($Scope -ceq '333dec1609') { Get-Callback333NinthIdentity } else { Get-Callback333RetryIdentity }
        $transition = Get-CallbackStationReplacementTransition $prior.replacementScope
        $transition.priorScope = $prior.replacementScope
        $transition.readyAction = 'no-answer-333-retry-bootstrap-ready'
        foreach ($key in 'tenant','queue','binding','bootstrap','delivery') { $transition.$key = $prior.$key }
        $transition.retiredTenants += $prior.tenant
        $transition.platformSHA = $prior.closedPlatformTemplateSHA256
        $transition.platformPod = $prior.closedPlatformPod
        $transition.platformReplicaSet = $prior.closedPlatformReplicaSet
        $transition.bootstrapSecretUID = $prior.bootstrapCredentialUID
        $transition.deliverySecretUID = $prior.deliveryCredentialUID
        $transition.bootstrapRootUID = $prior.bootstrapTrustUID
        $transition.deliveryRootUID = $prior.deliveryTrustUID
        $transition.acceptanceSecretUID = $identity.loginSecretUID
        return $transition
    }
    if ($Scope -ceq '333dec1607') {
        $previous = Get-CallbackStationReplacementTransition '333dec1606'
        $prior = Get-Callback333NoAnswerIdentity
        $identity = Get-Callback333SuccessorIdentity
        return [pscustomobject]@{
            priorScope=$prior.replacementScope
            readyAction='no-answer-333-successor-bootstrap-ready'
            tenant=$prior.tenant
            queue=$prior.queue
            binding=$prior.binding
            retiredTenants=$previous.retiredTenants + $prior.tenant
            historyFiles=$previous.historyFiles
            platformSHA='7a8ba36e3ca39b5acd63bd8643c40e5dcc83c5a65879d7eb35ab2976bc4cb8a6'
            platformPod='eb7cd933-95a8-4ba7-8d58-82abe150a431'
            platformReplicaSet='a3557e74-2d2c-4261-9122-c8a64b8f6590'
            bootstrap=$prior.bootstrap
            delivery=$prior.delivery
            bootstrapSecretUID=$prior.bootstrapCredentialUID
            deliverySecretUID=$prior.deliveryCredentialUID
            bootstrapRootUID=$prior.bootstrapTrustUID
            deliveryRootUID=$prior.deliveryTrustUID
            acceptanceSecretUID=$identity.loginSecretUID
        }
    }
    if ($Scope -ceq '333dec1606') {
        $previous = Get-CallbackStationReplacementTransition '333dec1605'
        $prior = Get-Callback333PlatformPreflightIdentity '333dec1605'
        $identity = Get-Callback333NoAnswerIdentity
        return [pscustomobject]@{
            priorScope=$prior.scope
            readyAction='no-answer-333-bootstrap-ready'
            tenant=$prior.tenant
            queue=$prior.queue
            binding=$prior.binding
            retiredTenants=$previous.retiredTenants + $prior.tenant
            historyFiles=$previous.historyFiles
            completedPlatformPredecessor=$true
            platformSHA=$prior.standbyPlatformTemplateSHA256
            platformPod=$prior.standbyPlatformPod
            platformReplicaSet=$prior.standbyPlatformReplicaSet
            bootstrap=$prior.bootstrap
            delivery=$prior.delivery
            bootstrapSecretUID=$prior.bootstrapCredentialUID
            deliverySecretUID=$prior.deliveryCredentialUID
            bootstrapRootUID=$prior.bootstrapTrustUID
            deliveryRootUID=$prior.deliveryTrustUID
            acceptanceSecretUID=$identity.loginSecretUID
        }
    }
}

function Get-Callback333EleventhIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333Eleventh
    $previous = Get-Callback333TenthIdentity
    if ($identity.replacementScope -cne '333dec1611' -or
        $identity.candidateScope -cne '333dec1611' -or
        $identity.scope -cne '333dec1611' -or
        $identity.tenant -cne 'a5de83dc-eb7d-436d-afa0-ffff366c56c3' -or
        $identity.agent -cne '610e9210-3832-4603-9592-51150e4e3da5' -or
        $identity.queue -cne '7a03ed62-a05d-41c1-9162-4f1022b5f968' -or
        $identity.workflow -cne '54def6bd-cc52-4667-9dad-c7b2e61c007c' -or
        $identity.workflowDigest -cne '60079a2cf5526d8aef4619cd3ffab5db404b47240260f07bd70fd7d3527a2ecc' -or
        $identity.loginSecretUID -cne '127d7439-5345-423d-be5b-f47a4a55f530' -or
        $identity.binding -cne '18c9a5a5-8728-4131-939e-10062edd3ba7' -or
        $identity.generation -cne '2a0dfd82-f866-4cdd-b793-8b9cc9c85d54' -or
        $identity.runtime -cne 'a16590e0-d0a2-412b-bdd0-5fddfa3dda13' -or
        $identity.nativeSecret -cne 'callback-station-native-a16590e0d0a2' -or
        $identity.predecessorSipUID -cne '0734a396-576a-4567-ace2-f1330437487b' -or
        $identity.workflowRevision -cne '1' -or
        $identity.postgresPod -cne $previous.postgresPod -or $identity.voice -cne $previous.voice -or $identity.platform -cne $previous.platform) {
        throw 'The commissioned 11 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333EleventhProof {
    $evidence = Join-Path $PSScriptRoot '../../.cache/ppv2-333-installed-candidate'
    $proof = & (Join-Path $PSScriptRoot 'Close-Callback333NoAnswerRoute.ps1') -Tenth -ProofOnly `
        -EvidencePath (Join-Path $evidence 'no-answer-tenth-installed.json') `
        -NativeEvidencePath (Join-Path $evidence 'no-answer-tenth-native.json')
    if ($proof -isnot [string] -or !$proof.StartsWith('SELECT (')) { throw 'Missing 10 predecessor proof.' }
    $proof.Trim().TrimEnd(';')
}

function Get-Callback333TenthIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333Tenth
    $previous = Get-Callback333NinthIdentity
    if ($identity.replacementScope -cne '333dec1610' -or
        $identity.candidateScope -cne '333dec1610' -or
        $identity.scope -cne '333dec1610' -or
        $identity.tenant -cne '50026b51-5001-4a3b-a9db-000a928e09f6' -or
        $identity.agent -cne '10bb5967-2ea1-4b2b-81bf-bc0daaa2c82e' -or
        $identity.queue -cne '4c7a8791-f720-4a1c-b3a5-0ab2101b9081' -or
        $identity.workflow -cne '68d0e22d-36ee-4fa6-b3e4-6574d5eb6832' -or
        $identity.workflowDigest -cne '51cf60d25b25853867186195ab486d3c92b56c547c385209f02b5601306d9047' -or
        $identity.loginSecretUID -cne '3ad2e521-d36d-4110-b937-bfd50d12f9a6' -or
        $identity.binding -cne 'e9fcec79-d48b-4b37-9041-e611cfaf35be' -or
        $identity.generation -cne 'df6cb345-251a-4ceb-a40c-6051e2d7c7f2' -or
        $identity.runtime -cne 'f1974792-7431-457b-b944-8ae40d493f79' -or
        $identity.nativeSecret -cne 'callback-station-native-f19747927431' -or
        $identity.predecessorSipUID -cne 'd43d7945-34c0-4deb-9f23-8576e377395e' -or
        $identity.workflowRevision -cne '1' -or
        $identity.postgresPod -cne $previous.postgresPod -or $identity.voice -cne $previous.voice -or $identity.platform -cne $previous.platform) {
        throw 'The commissioned 10 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333TenthProof {
    $sql = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed09.sql')).Trim().TrimEnd(';')
    if (!$sql) { throw 'Missing 09 predecessor proof.' }
    $earlier = Get-Callback333NinthProof
    "SELECT ($earlier) AND ($sql)"
}

function Get-Callback333NinthIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333Ninth
    $previous = Get-Callback333RetryIdentity
    if ($identity.replacementScope -cne '333dec1609' -or
        $identity.candidateScope -cne '333dec1609' -or
        $identity.scope -cne '333dec1609' -or
        $identity.tenant -cne 'c0992620-b20f-491d-9cc2-783e89778a4e' -or
        $identity.agent -cne 'ed0a09ad-4820-436a-95b0-0b3265501a17' -or
        $identity.queue -cne '446848b8-4fa9-44d0-88de-c6f945d8b5c9' -or
        $identity.workflow -cne '208aec88-ea47-4c16-8fd8-ce57147e3ddd' -or
        $identity.workflowDigest -cne 'a30404ccd68a68d274480db3c269c4133877c2378a7a48c54dcefdcf2aef4059' -or
        $identity.loginSecretUID -cne 'c9693865-cc28-4c97-bdf0-96a270df6119' -or
        $identity.binding -cne 'ec8c27bf-52c0-4590-8e41-adec7863d9de' -or
        $identity.generation -cne '3fc38c69-3c81-4426-b0eb-425757be0a1a' -or
        $identity.runtime -cne '8f309fc0-c0c8-4d42-821d-10e6a987d5da' -or
        $identity.nativeSecret -cne 'callback-station-native-8f309fc0c0c8' -or
        $identity.predecessorSipUID -cne 'c9b3b9f7-b7ed-447f-a25d-cc2500f6a45b' -or
        $identity.workflowRevision -cne '1' -or
        $identity.postgresPod -cne $previous.postgresPod -or $identity.voice -cne $previous.voice -or $identity.platform -cne $previous.platform) {
        throw 'The commissioned 09 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333NinthProof {
    $sql = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed.sql')).Trim().TrimEnd(';')
    if (!$sql) { throw 'Missing 08 post-Park predecessor proof.' }
    $earlier = Get-Callback333RetryProof
    "SELECT ($earlier) AND ($sql)"
}

function Get-Callback333RetryIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333Retry
    $previous = Get-Callback333SuccessorIdentity
    if ($identity.replacementScope -cne '333dec1608' -or $identity.candidateScope -cne '333dec1608' -or
        $identity.tenant -cne 'f4a62238-19d4-418c-9228-cf6876564821' -or $identity.queue -cne 'a31a7ca1-3388-4ce6-8338-e5cd8051c950' -or
        $identity.agent -cne '8350342c-a80a-4ebf-a6c1-202862851bd1' -or $identity.workflow -cne '2985eca2-1b44-4214-a0ba-d8bd4ba6e58a' -or
        $identity.workflowRevision -ne 1 -or $identity.workflowDigest -cne '167377dc023f22ea5e4967d7b6ce69ba3a0a0479733a2d0af08cf7702ca200af' -or
        $identity.loginSecretUID -cne 'd9524056-5f9d-4f22-8d45-e6a2bc75b3df' -or $identity.binding -cne '5c95ea84-b614-4802-b672-6ebec4425a4a' -or
        $identity.runtime -cne '0975fa9e-4ad2-4131-b470-39b14d312fb9' -or $identity.nativeSecret -cne 'callback-station-native-0975fa9e4ad2' -or
        $identity.generation -cne '10081de2-341f-44bf-af87-98d468a00fea' -or $identity.postgresPod -cne $previous.postgresPod -or
        $identity.voice -cne $previous.voice -or $identity.platform -cne $previous.platform) {
        throw 'The commissioned 08 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333RetryProof {
    . (Join-Path $PSScriptRoot 'Get-Callback333ClaimedFailureProof.ps1')
    $proof = Get-Callback333ClaimedFailureProof
    if (!$proof) { throw 'Missing the claimed 07 predecessor proof.' }
    $cold = Get-Callback333SuccessorProof
    "SELECT ($cold) AND ($($proof.Trim().TrimEnd(';')))"
}

function Get-Callback333SuccessorIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333Successor
    $previous = Get-Callback333NoAnswerIdentity
    if ($identity.replacementScope -cne '333dec1607' -or $identity.candidateScope -cne '333dec1607' -or
        $identity.tenant -cne 'c7f6483a-b1a1-42fe-8e0e-823160274055' -or $identity.queue -cne '2e5912fb-116a-46bc-8fd6-a2b9cab1ac8c' -or
        $identity.agent -cne '6e0722ea-bbcc-4315-a163-0fec9c35ce69' -or $identity.workflow -cne '5ae133d4-84d2-4900-851f-6187cdea9b70' -or
        $identity.workflowRevision -ne 1 -or $identity.workflowDigest -cne 'bfe3f7e0779c637ed06329dcb40fd9f9bffbcd16de0e9d05ee5f2e4eadfa988b' -or
        $identity.loginSecretUID -cne '57b5589b-131c-437c-b3f2-d74edf155dd2' -or $identity.binding -cne 'eb0d3651-d71c-4101-ab23-3977f0b31e73' -or
        $identity.runtime -cne '96fc19eb-f513-4bf6-af0b-70aa1b6ee287' -or $identity.nativeSecret -cne 'callback-station-native-96fc19ebf513' -or
        $identity.generation -cne '08210b17-c387-46cc-8911-736508e47c68' -or $identity.postgresPod -cne '86ef0fae-7166-41d5-9391-5ddd881b969b' -or
        $identity.voice -cne $previous.voice -or $identity.platform -cne $previous.platform) {
        throw 'The commissioned 07 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333SuccessorProof {
    . (Join-Path $PSScriptRoot 'Get-Callback333ColdFailureProof.ps1')
    $proof = Get-Callback333ColdFailureProof
    if (!$proof) { throw 'Missing the cold 06 predecessor proof.' }
    "$proof AND EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE runtime_id='d62fd12f-eaba-4136-bcfb-a235d316ca7a' AND retired_at IS NOT NULL AND drained_at IS NOT NULL)"
}

function Get-Callback333NoAnswerIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).installedNoAnswer333
    if ($identity.replacementScope -cne '333dec1606' -or $identity.tenant -cne 'a98956e3-ae77-4dae-b490-ace2946ead01' -or
        $identity.queue -cne 'd172e812-14c5-4941-bc25-7c7239e480dd' -or $identity.workflow -cne '12666acb-d7cf-41ab-97cd-6f84d92f7804' -or
        $identity.workflowRevision -ne 1 -or $identity.workflowDigest -cne '410a9a0ce3bef75a191128fc507071e03e6b1f6c19febf8da85586cc66b09587' -or
        $identity.loginSecretUID -cne '5af75769-a080-458f-a4a7-0054ff0fc8fa' -or $identity.agent -cne '47e5bd60-bd82-48b1-87f0-c1dab2cb7662' -or
        $identity.binding -cne 'b49d0438-8af6-41e0-8de8-d2fa1b937a88' -or $identity.runtime -cne 'd62fd12f-eaba-4136-bcfb-a235d316ca7a' -or
        $identity.generation -cne '7d2573b1-9d64-4fb8-8ba4-3ad8603a5417' -or $identity.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
        $identity.platform -cne 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a') {
        throw 'The commissioned 06 no-answer fixture identity changed.'
    }
    $identity
}

function Get-Callback333NoAnswerPredecessorProof([string] $EvidencePath,[switch] $RetainedHistory) {
    if (!$EvidencePath) { throw 'The 06 operator requires the completed 05 installed evidence file.' }
    $prior = Get-Callback333PlatformPreflightIdentity '333dec1605'
    $proof = & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -AcceptanceScope '333dec1605' -EvidencePath $EvidencePath -ProofOnly -RetainedHistory:$RetainedHistory
    if ($proof -isnot [string] -or !$proof.StartsWith('SELECT count(*)=1',[StringComparison]::Ordinal)) {
        throw 'The completed 05 predecessor history is unavailable.'
    }
    "SELECT ($($proof.Trim().TrimEnd(';'))) AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('$($prior.tenant)','$($prior.queue)','$($prior.binding)') AND NOT enabled AND drained AND disabled_at IS NOT NULL)"
}

function Get-Callback333PlatformPreflightIdentity([string] $Scope = '333dec1604') {
    $registry = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($Scope -ceq '333dec1605') {
        $identity = $registry.platformPreflight333Retry
        if ($identity.scope -cne $Scope -or $identity.tenant -cne 'd1baf3e5-28e1-483f-ada1-68b50cfd7841' -or
            $identity.queue -cne '50b173f6-d4bd-4e1a-939a-851cf59bfe37' -or $identity.workflow -cne '4213c03d-29c2-4f17-b7fa-8afe4ac7f3ff' -or
            $identity.workflowRevision -ne 1 -or $identity.loginSecretUID -cne '638be336-40a8-414d-85b8-f58b3d297315' -or
            $identity.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
            $identity.binding -cne '53f972eb-8f8d-4c13-b24a-7b37676b93d2' -or
            $identity.runtime -cne 'd098987d-b373-4aa1-8b76-2b97ea475c1b' -or $identity.generation -cne '1e16bdd4-3ff0-458d-bdd7-de3c42ca9f7e' -or
            $identity.prepareSourceVoicePod -cne '5bc2665b-4c9a-44e5-a859-36e19364ebc5' -or
            $identity.prepareSourceReplicaSet -cne 'db6e3d24-d9ea-46bf-bc9e-d07deac84ecb' -or
            $identity.predecessorSipUID -cne '1fa9ef22-c4cf-4980-af09-68579e2b85d8' -or
            $identity.platform -cne $registry.platformPreflight333.platform -or $identity.voice -cne $registry.platformPreflight333.voice -or
            $identity.predecessorVoiceImage -cne $registry.platformPreflight333.voice) {
            throw 'The commissioned 05 platform preflight and restored 04 predecessor identities changed.'
        }
        return $identity
    }
    if ($Scope -cne '333dec1604') { throw 'The platform preflight identity requires a commissioned exact scope.' }
    $identity = $registry.platformPreflight333
    if ($identity.scope -cne '333dec1604' -or $identity.tenant -cne 'ca715421-25df-4076-9a3e-359b29984e04' -or
        $identity.queue -cne '21a34ac9-6c4a-42a7-aa71-b940e20beb0c' -or $identity.workflow -cne 'f0868ca0-7668-49ec-bf67-ef22b907b121' -or
        $identity.workflowRevision -ne 1 -or $identity.loginSecretUID -cne 'a21ef97d-d352-412c-b39e-bdd5f9014710' -or
        $identity.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
        $identity.runtime -cne 'cbce5d8c-2868-4133-bab5-4b6bf56abe39' -or $identity.generation -cne 'cb653ce5-e874-4765-a658-d74f9cd06ddf' -or
        $identity.platform -cne 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a') {
        throw 'The commissioned 04 platform preflight identity changed.'
    }
    return $identity
}

function Get-Callback333ManualNextIdentity {
    $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).manual333Next
    if ($identity.scope -cne '333dec1603' -or $identity.tenant -cne '3a02c610-cf7d-4d2e-b376-aef696e5f9fd' -or
        $identity.queue -cne '1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4' -or $identity.workflow -cne '2f74d157-61fb-4e3b-84ce-fb7ff334cb76' -or
        $identity.workflowRevision -ne 1 -or $identity.loginSecretUID -cne 'af11c1b4-d977-452b-8fef-f4ed184c444a' -or
        $identity.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
        $identity.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
        throw 'The commissioned 03 manual Platform identity changed.'
    }
    return $identity
}

function Get-CallbackStationDiagnosticPlatformImage([string] $Scope) {
    if ($Scope -ceq '333dec1611') { return (Get-Callback333EleventhIdentity).platform }
    if ($Scope -ceq '333dec1610') { return (Get-Callback333TenthIdentity).platform }
    if ($Scope -ceq '333dec1609') { return (Get-Callback333NinthIdentity).platform }
    if ($Scope -ceq '333dec1608') { return (Get-Callback333RetryIdentity).platform }
    if ($Scope -ceq '333dec1607') { return (Get-Callback333SuccessorIdentity).platform }
    if ($Scope -ceq '333dec1606') { return (Get-Callback333NoAnswerIdentity).platform }
    if ($Scope -cin @('333dec1604','333dec1605')) { return (Get-Callback333PlatformPreflightIdentity $Scope).platform }
    if ($Scope -ceq '333dec1603') { return (Get-Callback333ManualNextIdentity).platform }
    if ($Scope -ceq '333dec1602') {
        $identity = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json).manual333Retry
        if ($identity.scope -cne $Scope -or $identity.tenant -cne '1248ef6c-2b59-4a36-b496-772549d4ac45' -or
            $identity.queue -cne '2657b2fa-2ca7-47d3-89a5-8284f88a9b9b' -or
            $identity.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The commissioned 3.33 retry Platform identity changed.'
        }
        return $identity.platform
    }
    if ($Scope -ceq '333dec1601') {
        return 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a'
    }
    if ($Scope -cnotin @('332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) { return }
    $identity = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json
    if ($identity.replacement -cne '332dec13e2' -or $identity.subsequentReplacement -cne '332dec13f3' -or
        $identity.protectedReplacement -cne '332dec13f4' -or ($Scope -ceq '332dec13f5' -and $identity.preparedReplacement -cne $Scope) -or
        ($Scope -ceq '332dec13f6' -and $identity.tenthReplacement -cne $Scope) -or
        ($Scope -ceq '332dec13f7' -and $identity.eleventhReplacement -cne $Scope) -or
        $identity.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
        throw 'The commissioned diagnostic Platform image is invalid.'
    }
    if ($Scope -cin @('332dec13f8','332dec13f9')) {
        if ($identity.twelfthReplacement -cne '332dec13f8' -or
            ($Scope -ceq '332dec13f9' -and $identity.thirteenthReplacement -cne $Scope) -or $identity.twelfthPlatform -ceq $identity.platform -or
            $identity.twelfthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The replacement requires the commissioned Browser answer Platform image digest.'
        }
        return $identity.twelfthPlatform
    }
    if ($Scope -cin @('332dec13fa','332dec13fb')) {
        if ($identity.fourteenthReplacement -cne '332dec13fa' -or
            ($Scope -ceq '332dec13fb' -and $identity.fifteenthReplacement -cne $Scope) -or
            $identity.fourteenthPlatform -ceq $identity.platform -or
            $identity.fourteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The fourteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.fourteenthPlatform
    }
    if ($Scope -ceq '332dec13fc') {
        if ($identity.sixteenthReplacement -cne $Scope -or
            $identity.sixteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform) -or
            $identity.sixteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The sixteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.sixteenthPlatform
    }
    if ($Scope -ceq '332dec13fd') {
        if ($identity.seventeenthReplacement -cne $Scope -or
            $identity.seventeenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,$identity.sixteenthPlatform) -or
            $identity.seventeenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The seventeenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.seventeenthPlatform
    }
    if ($Scope -ceq '332dec13fe') {
        if ($identity.eighteenthReplacement -cne $Scope -or
            $identity.eighteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,
                $identity.sixteenthPlatform,$identity.seventeenthPlatform) -or
            $identity.eighteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The eighteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.eighteenthPlatform
    }
    if ($Scope -ceq '332dec13ff') {
        if ($identity.nineteenthReplacement -cne $Scope -or
            $identity.nineteenthPlatform -cin @($identity.platform,$identity.twelfthPlatform,$identity.fourteenthPlatform,
                $identity.sixteenthPlatform,$identity.seventeenthPlatform,$identity.eighteenthPlatform) -or
            $identity.nineteenthPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'The nineteenth replacement requires its commissioned exact Platform image digest.'
        }
        return $identity.nineteenthPlatform
    }
    $identity.platform
}
